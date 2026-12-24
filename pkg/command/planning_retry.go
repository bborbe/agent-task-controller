// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command

import (
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	lib "github.com/bborbe/agent"
	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"
	domain "github.com/bborbe/vault-cli/pkg/domain"
	"github.com/golang/glog"
	"github.com/google/uuid"

	"github.com/bborbe/agent-task-controller/pkg/lock"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/prcomment"
	"github.com/bborbe/agent-task-controller/pkg/result"
	"github.com/bborbe/agent-task-controller/pkg/vaultapi"
)

// maxControllerPlanningRetries is the frozen cap on controller-side planning
// retries. Invariant per spec 003 — never an env var, CLI flag, config field,
// or CRD field.
const maxControllerPlanningRetries = 3

// Lock-check retry schedule: delays 1, 2, 4, 8 minutes, then every 10 minutes,
// bounded by a 60-minute window from the first suppression.
const (
	lockRetryInitialDelay = time.Minute
	lockRetryWindow       = 60 * time.Minute
)

var lockRetryDelays = []time.Duration{
	1 * time.Minute,
	2 * time.Minute,
	4 * time.Minute,
	8 * time.Minute,
	10 * time.Minute,
	10 * time.Minute,
	10 * time.Minute,
	10 * time.Minute,
}

//counterfeiter:generate -o ../../mocks/planning_retry_gate.go --fake-name PlanningRetryGate . PlanningRetryGate

// PlanningRetryGate decides whether a failed pr-review planning result should be
// retried controller-side. Handle inspects the incoming result and the on-disk
// task state and, when the retry gate matches, performs the retry write (counter
// bump + ## Progress append + phase reset + fresh task_identifier) and returns
// handled=true. When the gate does not match (non-pr-review, non-planning,
// success/skipped, no failure marker, or counter already at cap in this prompt),
// it returns handled=false and the caller falls through to the default
// WriteResult path.
type PlanningRetryGate interface {
	Handle(ctx context.Context, req lib.Task) (handled bool, err error)
	// RetryPending re-checks the pending suppressed escalations whose next attempt is
	// due and performs the escalation write and COMMENT for the ones now allowed.
	RetryPending(ctx context.Context)
	// RunRetryLoop calls RetryPending every interval until ctx is done.
	RunRetryLoop(ctx context.Context, interval time.Duration) error
}

// NewPlanningRetryGate constructs the gate. vaultName is the controller's
// VAULT_NAME, used to heal legacy task files that lack a target_vault stamp.
// taskDir is only used to render the human-facing PR comment, which names the
// task by a path-shaped string; the write itself addresses the task by
// identifier. lockClient and lockEnabled gate the pre-effect lock check; when
// lockEnabled is false no check is made and no retry loop runs.
func NewPlanningRetryGate(
	client vaultapi.Client,
	taskDir string,
	vaultName string,
	currentDateTime libtime.CurrentDateTimeGetter,
	prCommenter prcomment.PRCommenter,
	m metrics.Metrics,
	humans result.HumanAssignees,
	lockClient lock.Client,
	lockEnabled bool,
) PlanningRetryGate {
	return &planningRetryGate{
		client:          client,
		taskDir:         taskDir,
		vaultName:       vaultName,
		currentDateTime: currentDateTime,
		prCommenter:     prCommenter,
		metrics:         m,
		humanAssignees:  humans,
		lockClient:      lockClient,
		lockEnabled:     lockEnabled,
		pending:         make(map[string]*pendingLockRetry),
	}
}

type planningRetryGate struct {
	client          vaultapi.Client
	taskDir         string
	vaultName       string
	currentDateTime libtime.CurrentDateTimeGetter
	prCommenter     prcomment.PRCommenter
	metrics         metrics.Metrics
	// humanAssignees names the assignee values that are human owners, so the
	// human_review chokepoint retains them instead of clearing them.
	humanAssignees result.HumanAssignees
	lockClient     lock.Client
	lockEnabled    bool
	pendingMu      sync.Mutex
	pending        map[string]*pendingLockRetry
}

// pendingLockRetry is one suppressed escalation waiting for the lock to clear.
// taskID is the identifier from the fresh read that produced the suppression.
type pendingLockRetry struct {
	taskID              string
	req                 lib.Task
	reason              string
	attempt             int
	nextAttemptAt       time.Time
	initialSuppressedAt time.Time
}

func (g *planningRetryGate) Handle(ctx context.Context, req lib.Task) (handled bool, err error) {
	if !g.matchesRetryGate(req) {
		return false, nil
	}

	task, err := g.client.ReadTask(ctx, string(req.TaskIdentifier))
	if err != nil {
		if errors.Is(err, vaultapi.ErrNotFound) {
			glog.Warningf(
				"planning-retry: task file not found for %s; skipping",
				req.TaskIdentifier,
			)
			return false, nil
		}
		return false, errors.Wrapf(ctx, err, "planning-retry: read task")
	}

	existingFrontmatter := lib.TaskFrontmatter(task.Frontmatter)

	phase := existingFrontmatter.Phase()
	phaseValue := ""
	if phase != nil {
		phaseValue = phase.String()
	}
	// phaseValue is "" when phase is nil, and "" never equals planning, so the
	// single comparison covers the absent-phase case too.
	if phaseValue != domain.TaskPhasePlanning.String() {
		glog.V(3).
			Infof("planning-retry: task %s on-disk phase=%s; skipping gate", req.TaskIdentifier, phaseValue)
		return false, nil
	}

	count, _ := existingFrontmatter.Int("planning_retry_count")
	if count < 0 {
		count = 0
	}

	if count >= maxControllerPlanningRetries {
		return g.escalate(ctx, req, task)
	}

	// Re-read before writing: the typed PATCH carries no compare-and-swap of its
	// own, so this second read is the baseline the retry change is checked
	// against. A task that moved between the two reads must not be forced back
	// to planning.
	current, err := g.client.ReadTask(ctx, task.ID)
	if err != nil {
		if errors.Is(err, vaultapi.ErrNotFound) {
			glog.Warningf(
				"planning-retry: task file not found for %s; skipping",
				req.TaskIdentifier,
			)
			return false, nil
		}
		return false, errors.Wrapf(ctx, err, "planning-retry: re-read task")
	}

	reason := g.extractReason(string(req.Content))
	ts := g.currentDateTime.Now().UTC().Format(time.RFC3339)

	fields, newBody, changed := g.buildRetryChange(current, count, reason, ts)
	if !changed {
		return true, nil
	}

	if _, err := g.client.PatchTaskWithBody(ctx, current.ID, fields, newBody); err != nil {
		return false, errors.Wrapf(
			ctx,
			err,
			"planning-retry: write retry for task %s",
			req.TaskIdentifier,
		)
	}

	g.metrics.PlanningRetryTotal("retry").Inc()
	glog.V(2).Infof(
		"planning-retry: attempt %d/3 for task %s (reason=%q)",
		count+1,
		req.TaskIdentifier,
		reason,
	)
	return true, nil
}

func (g *planningRetryGate) matchesRetryGate(req lib.Task) bool {
	taskType := req.Frontmatter.TaskType()
	if taskType != lib.TaskTypePRReview &&
		req.Frontmatter.Assignee() != lib.TaskAssignee("pr-reviewer-agent") {
		glog.V(3).
			Infof("planning-retry: task %s is not pr-review (task_type=%q, assignee=%q); skipping gate", req.TaskIdentifier, taskType, req.Frontmatter.Assignee())
		return false
	}
	if !hasFailureMarker(string(req.Content)) {
		glog.V(2).
			Infof("planning-retry: no failure signal; skipping retry gate for task %s", req.TaskIdentifier)
		return false
	}
	return true
}

func hasFailureMarker(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Status: failed") {
			return true
		}
	}
	return false
}

func (g *planningRetryGate) extractReason(content string) string {
	afterMarker := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if afterMarker {
			if trimmed != "" {
				return sanitizeReason(trimmed)
			}
		}
		if strings.HasPrefix(trimmed, "Status: failed") {
			afterMarker = true
		}
	}
	return sanitizeReason(strings.TrimSpace(content))
}

func sanitizeReason(raw string) string {
	var builder strings.Builder
	for _, r := range raw {
		if r == '\r' || r == '\n' {
			builder.WriteRune(' ')
			continue
		}
		if r < 0x20 && r != ' ' {
			continue
		}
		builder.WriteRune(r)
	}
	sanitized := strings.TrimSpace(builder.String())
	if utf8.RuneCountInString(sanitized) > 200 {
		return string([]rune(sanitized)[:200])
	}
	return sanitized
}

// buildRetryChange computes the field set and body for one retry write against
// the freshly-read task. count is the baseline Handle decided on: a task whose
// counter or phase moved since that read produces changed=false, so a stale read
// never forces a task back into planning. The same read supplies the body, so
// the duplicate-bullet guard sees the bytes the write is about to replace.
func (g *planningRetryGate) buildRetryChange(
	current *vaultapi.Task,
	count int,
	reason string,
	ts string,
) (fields map[string]any, body string, changed bool) {
	fm := lib.TaskFrontmatter(current.Frontmatter)

	onDiskCount, _ := fm.Int("planning_retry_count")
	if onDiskCount != count {
		return nil, "", false
	}
	// Re-check the phase against THIS read, not the one Handle saw: the task may
	// have moved past planning between the two reads, and a stale read must never
	// force it back to planning.
	if phase := fm.Phase(); phase == nil ||
		phase.String() != domain.TaskPhasePlanning.String() {
		return nil, "", false
	}

	retryLine := "retry " + strconv.Itoa(count+1) + "/3: " + reason + " at " + ts
	retryLineBullet := "- " + retryLine
	for _, line := range strings.Split(current.Body, "\n") {
		if strings.TrimSpace(line) == retryLineBullet {
			return nil, "", false
		}
	}

	fields = map[string]any{
		"planning_retry_count": count + 1,
		"phase":                "planning",
		"task_identifier":      uuid.NewString(),
	}
	g.healTargetVault(fields, fm)

	return fields, appendProgressLine(current.Body, retryLineBullet), true
}

func (g *planningRetryGate) escalate(
	ctx context.Context,
	req lib.Task,
	task *vaultapi.Task,
) (bool, error) {
	reason := g.extractReason(string(req.Content))
	ts := g.currentDateTime.Now().UTC().Format(time.RFC3339)

	// Re-read for the same reason buildRetryChange does: the typed PATCH carries
	// no compare-and-swap, so the write is checked against a read taken here.
	current, err := g.client.ReadTask(ctx, task.ID)
	if err != nil {
		if errors.Is(err, vaultapi.ErrNotFound) {
			glog.Warningf(
				"planning-retry: task file not found for %s; skipping",
				req.TaskIdentifier,
			)
			return false, nil
		}
		return false, errors.Wrapf(ctx, err, "planning-retry: re-read task for escalation")
	}

	fields, newBody, firstEscalation, changed := g.buildEscalationChange(current, reason, ts)
	if !changed {
		return true, nil
	}

	if g.lockEnabled && g.suppressOnLock(ctx, current, req, reason) {
		return true, nil
	}

	if err := g.applyEscalation(
		ctx,
		current,
		req,
		reason,
		fields,
		newBody,
		firstEscalation,
	); err != nil {
		return false, err
	}
	return true, nil
}

// lockCheckOutcome is the classification of one lock check.
type lockCheckOutcome string

const (
	lockCheckOutcomeFree   lockCheckOutcome = "free"
	lockCheckOutcomeOwnJob lockCheckOutcome = "own_job"
	lockCheckOutcomeLocked lockCheckOutcome = "locked"
	lockCheckOutcomeError  lockCheckOutcome = "error"
)

// suppressOnLock runs the pre-effect check and reports whether the escalation
// must be suppressed. It counts the check outcome, logs the skip/failure event
// and records a pending retry on suppression.
func (g *planningRetryGate) suppressOnLock(
	ctx context.Context,
	current *vaultapi.Task,
	req lib.Task,
	reason string,
) bool {
	outcome, lockJob, checkErr := g.checkLock(ctx, current)
	switch outcome {
	case lockCheckOutcomeFree, lockCheckOutcomeOwnJob:
		return false
	case lockCheckOutcomeLocked:
		glog.Infof("event=lock_check_skipped task=%s lock_job=%s", current.ID, lockJob)
	case lockCheckOutcomeError:
		glog.Warningf("event=lock_check_failed task=%s err=%v", current.ID, checkErr)
	}
	g.addPendingLockRetry(current.ID, req, reason)
	return true
}

// checkLock calls the lock client and classifies the answer with the own-job
// rule. A live lock held by the very job that delivered the result is allowed;
// any other live lock or any check failure fails closed.
func (g *planningRetryGate) checkLock(
	ctx context.Context,
	current *vaultapi.Task,
) (lockCheckOutcome, string, error) {
	if g.lockClient == nil {
		g.metrics.LockCheckTotal(string(lockCheckOutcomeError)).Inc()
		return lockCheckOutcomeError, "", errors.Errorf(ctx, "lock check client is nil")
	}
	state, err := g.lockClient.Check(ctx, current.ID)
	if err != nil {
		g.metrics.LockCheckTotal(string(lockCheckOutcomeError)).Inc()
		return lockCheckOutcomeError, "", err
	}
	now := g.currentDateTime.Now().UTC().Time()
	if lock.Free(state) || lock.Expired(state, now) {
		g.metrics.LockCheckTotal(string(lockCheckOutcomeFree)).Inc()
		return lockCheckOutcomeFree, state.LockJob, nil
	}
	currentJob := lib.TaskFrontmatter(current.Frontmatter).CurrentJob()
	if lock.Live(state, now) && state.LockJob != "" && currentJob != "" &&
		state.LockJob == currentJob {
		g.metrics.LockCheckTotal(string(lockCheckOutcomeOwnJob)).Inc()
		return lockCheckOutcomeOwnJob, state.LockJob, nil
	}
	g.metrics.LockCheckTotal(string(lockCheckOutcomeLocked)).Inc()
	return lockCheckOutcomeLocked, state.LockJob, nil
}

// applyEscalation performs the escalation write and, on the first escalation,
// posts the COMMENT and counts the exhausted metric. escalate and RetryPending
// share this one helper so the single-write and single-comment guard is the
// same code path.
func (g *planningRetryGate) applyEscalation(
	ctx context.Context,
	current *vaultapi.Task,
	req lib.Task,
	reason string,
	fields map[string]any,
	newBody string,
	firstEscalation bool,
) error {
	if _, err := g.client.PatchTaskWithBody(ctx, current.ID, fields, newBody); err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"planning-retry: escalation write for task %s",
			req.TaskIdentifier,
		)
	}

	if firstEscalation {
		commentBody := "Automated pr-review planning failed after 3 controller retries and 3 in-agent retries. Last error: " + reason + ". Please investigate " + g.taskRelPath(
			current,
		) + "."
		if commentErr := g.prCommenter.PostComment(
			ctx,
			lib.TaskFrontmatter(current.Frontmatter),
			commentBody,
		); commentErr != nil {
			glog.Warningf(
				"planning-retry: github COMMENT post failed: task=%s err=%v",
				req.TaskIdentifier,
				commentErr,
			)
		}
		g.metrics.PlanningRetryTotal("exhausted").Inc()
		glog.V(2).Infof(
			"planning-retry: exhausted after 3 retries for task %s; escalated to human_review",
			req.TaskIdentifier,
		)
	}
	return nil
}

// addPendingLockRetry records a suppressed escalation. A second suppression for
// a task that already has a pending entry leaves the existing entry unchanged.
func (g *planningRetryGate) addPendingLockRetry(taskID string, req lib.Task, reason string) {
	now := g.currentDateTime.Now().UTC().Time()
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	if _, exists := g.pending[taskID]; exists {
		return
	}
	g.pending[taskID] = &pendingLockRetry{
		taskID:              taskID,
		req:                 req,
		reason:              reason,
		attempt:             0,
		nextAttemptAt:       now.Add(lockRetryInitialDelay),
		initialSuppressedAt: now,
	}
}

// RetryPending re-checks due pending escalations. The snapshot is taken under
// the mutex and released before any network call; each entry is updated or
// dropped under a fresh lock.
func (g *planningRetryGate) RetryPending(ctx context.Context) {
	if !g.lockEnabled || g.lockClient == nil {
		return
	}
	now := g.currentDateTime.Now().UTC().Time()
	for _, entry := range g.snapshotDueLockRetries(now) {
		if ctx.Err() != nil {
			return
		}
		g.retryPendingEntry(ctx, entry, now)
	}
}

func (g *planningRetryGate) snapshotDueLockRetries(now time.Time) []pendingLockRetry {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	due := make([]pendingLockRetry, 0, len(g.pending))
	for _, entry := range g.pending {
		if entry.nextAttemptAt.After(now) {
			continue
		}
		due = append(due, *entry)
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].nextAttemptAt.Equal(due[j].nextAttemptAt) {
			return due[i].taskID < due[j].taskID
		}
		return due[i].nextAttemptAt.Before(due[j].nextAttemptAt)
	})
	return due
}

func (g *planningRetryGate) retryPendingEntry(
	ctx context.Context,
	entry pendingLockRetry,
	now time.Time,
) {
	current, err := g.client.ReadTask(ctx, entry.taskID)
	if err != nil {
		if errors.Is(err, vaultapi.ErrNotFound) {
			g.dropPendingLockRetry(entry.taskID)
			return
		}
		glog.Warningf(
			"event=lock_check_retry_read_failed task=%s err=%v",
			entry.taskID,
			err,
		)
		g.advancePendingLockRetry(entry, now)
		return
	}
	if !isPlanningPhase(current) || hasTerminalRetryMarker(current.Body) {
		g.dropPendingLockRetry(entry.taskID)
		return
	}
	outcome, _, checkErr := g.checkLock(ctx, current)
	switch outcome {
	case lockCheckOutcomeFree, lockCheckOutcomeOwnJob:
		g.retryEscalation(ctx, entry, current, now)
	case lockCheckOutcomeLocked:
		g.reschedulePendingLockRetry(entry, now)
	case lockCheckOutcomeError:
		glog.Warningf("event=lock_check_failed task=%s err=%v", current.ID, checkErr)
		g.reschedulePendingLockRetry(entry, now)
	}
}

func (g *planningRetryGate) retryEscalation(
	ctx context.Context,
	entry pendingLockRetry,
	current *vaultapi.Task,
	now time.Time,
) {
	ts := now.UTC().Format(time.RFC3339)
	fields, newBody, firstEscalation, changed := g.buildEscalationChange(
		current,
		entry.reason,
		ts,
	)
	if !changed {
		g.dropPendingLockRetry(entry.taskID)
		return
	}
	if err := g.applyEscalation(
		ctx,
		current,
		entry.req,
		entry.reason,
		fields,
		newBody,
		firstEscalation,
	); err != nil {
		glog.Warningf(
			"event=lock_check_retry_write_failed task=%s err=%v",
			entry.taskID,
			err,
		)
		g.advancePendingLockRetry(entry, now)
		return
	}
	g.metrics.LockCheckRetryTotal("succeeded").Inc()
	g.dropPendingLockRetry(entry.taskID)
}

func (g *planningRetryGate) reschedulePendingLockRetry(
	entry pendingLockRetry,
	now time.Time,
) {
	g.metrics.LockCheckRetryTotal("retried").Inc()
	g.advancePendingLockRetry(entry, now)
}

// advancePendingLockRetry moves a due pending entry to its next attempt on the
// growing-distance schedule, or exhausts it at the 60-minute window. The
// suppressed-check pass calls it via reschedulePendingLockRetry; the read and
// write error paths call it directly so a persistent storage error cannot keep
// the entry due for every tick forever.
func (g *planningRetryGate) advancePendingLockRetry(entry pendingLockRetry, now time.Time) {
	attempt := entry.attempt + 1
	delayIndex := attempt
	if delayIndex >= len(lockRetryDelays) {
		delayIndex = len(lockRetryDelays) - 1
	}
	nextAttemptAt := now.Add(lockRetryDelays[delayIndex])
	if nextAttemptAt.After(entry.initialSuppressedAt.Add(lockRetryWindow)) {
		glog.Warningf("event=lock_check_retry_exhausted task=%s", entry.taskID)
		g.metrics.LockCheckRetryTotal("exhausted").Inc()
		g.dropPendingLockRetry(entry.taskID)
		return
	}
	g.updatePendingLockRetry(entry.taskID, func(pending *pendingLockRetry) {
		pending.attempt = attempt
		pending.nextAttemptAt = nextAttemptAt
	})
}

func (g *planningRetryGate) updatePendingLockRetry(
	taskID string,
	update func(*pendingLockRetry),
) {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	if entry, ok := g.pending[taskID]; ok {
		update(entry)
	}
}

func (g *planningRetryGate) dropPendingLockRetry(taskID string) {
	g.pendingMu.Lock()
	defer g.pendingMu.Unlock()
	delete(g.pending, taskID)
}

// RunRetryLoop calls RetryPending every interval until ctx is done.
func (g *planningRetryGate) RunRetryLoop(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		<-ctx.Done()
		return nil
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			g.RetryPending(ctx)
		}
	}
}

func isPlanningPhase(current *vaultapi.Task) bool {
	phase := lib.TaskFrontmatter(current.Frontmatter).Phase()
	return phase != nil && phase.String() == domain.TaskPhasePlanning.String()
}

// terminalEscalationPrefix is the prefix of the escalation's terminal line in
// ## Progress. Retry writes keep their "- " bullet ("- retry 3/3: ..."),
// including the third retry; the escalation writes the bare line ("retry 3/3:
// ..."), so an earlier escalation is distinguishable from the third retry.
const terminalEscalationPrefix = "retry 3/3:"

func hasTerminalRetryMarker(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), terminalEscalationPrefix) {
			return true
		}
	}
	return false
}

// buildEscalationChange computes the field set and body for the escalation
// write. firstEscalation is false when the escalation's bare terminal line is
// already in the body, which keeps the caller from posting the comment or
// bumping the "exhausted" metric for a write that repeats an earlier one. The
// third retry's "- retry 3/3: ..." bullet does not count as that marker.
func (g *planningRetryGate) buildEscalationChange(
	current *vaultapi.Task,
	reason, ts string,
) (fields map[string]any, body string, firstEscalation bool, changed bool) {
	fm := lib.TaskFrontmatter(current.Frontmatter)

	// Re-check the phase against THIS read: a task that moved past planning
	// between the two reads must not be escalated back into the human queue.
	if phase := fm.Phase(); phase == nil ||
		phase.String() != domain.TaskPhasePlanning.String() {
		return nil, "", false, false
	}

	firstEscalation = !hasTerminalRetryMarker(current.Body)

	body = current.Body
	if firstEscalation {
		body = appendProgressLine(body, "retry 3/3: "+reason+" at "+ts)
	}

	// The phase is set on the map BEFORE the assignee decision: the chokepoint
	// only clears an assignee whose phase is already human_review.
	fm["phase"] = "human_review"
	fields = map[string]any{"phase": "human_review"}
	before, hadBefore := fm["assignee"]
	result.ClearAssigneeIfHumanReview(fm, g.humanAssignees)
	after, hasAfter := fm["assignee"]
	if hadBefore != hasAfter || before != after {
		fields["assignee"] = fm["assignee"]
	}
	// The chokepoint captures the outgoing assignee into previous_assignee before
	// clearing assignee (result.clearAssignee). A field PATCH writes only the keys
	// it names, so the capture has to be named here too — the whole-document
	// rewrite this replaced carried it implicitly, and dropping it loses the only
	// record of who held the task before it was parked.
	if prev, ok := fm["previous_assignee"]; ok {
		fields["previous_assignee"] = prev
	}

	g.healTargetVault(fields, fm)

	return fields, body, firstEscalation, true
}

// healTargetVault adds the target_vault stamp to a patch whose task file lacks
// it. The original heal-on-write mutated the whole frontmatter document before
// rewriting it; a field PATCH only writes the keys it names, so the stamp has to
// be named explicitly. A present value (any value) is never overridden — the
// same rule result.HealTargetVault enforces.
func (g *planningRetryGate) healTargetVault(fields map[string]any, fm lib.TaskFrontmatter) {
	if _, ok := fm["target_vault"]; !ok {
		fields["target_vault"] = g.vaultName
	}
}

// taskRelPath renders the vault-relative path a human reading the escalation PR
// comment can act on. The typed read reports no path, so it is derived from the
// task's title — the comment is for a human, and an identifier is less useful
// there than a path.
func (g *planningRetryGate) taskRelPath(t *vaultapi.Task) string {
	if g.taskDir == "" {
		return t.Title + ".md"
	}
	return filepath.Join(g.taskDir, t.Title+".md")
}

func appendProgressLine(body string, line string) string {
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if strings.Contains(body, "## Progress") {
		return body + line + "\n"
	}
	return body + "## Progress\n\n" + line + "\n"
}
