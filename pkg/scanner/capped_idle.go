// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"context"
	"time"

	lib "github.com/bborbe/agent"
	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"
	"github.com/golang/glog"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/pkg/result"
)

// cappedIdleStatuses are the statuses a capped record is escalated from.
//
// `in_progress` is the executor's default trigger status. `next` is the queued status
// a record can sit in without ever being spawned — and a capped `next` record is just
// as stuck, because moving it to `in_progress` only reaches the refusal. Measured on
// the openclaw vault 2026-11-14: of 925 capped records, the only non-terminal,
// idle, unassigned one was `probe-sentry-fix-agent-prod` at `status: next`, so an
// `in_progress`-only guard skipped the one row the sweep exists for.
//
// Terminal statuses are excluded: a record that already reached one has nothing left
// to rescue, and escalating it would rewrite history for no gain. `hold` is excluded
// too — it is the escalation's own output, and re-writing it every pass would be an
// endless no-op commit.
var cappedIdleStatuses = map[string]struct{}{
	"in_progress": {},
	"next":        {},
}

// cappedEscalatedStatus is the status the sweep moves a rescued record to.
//
// It aliases result.CappedEscalatedStatus so the sweep and the two write-site
// escalations (the increment executor and the result writer) cannot drift — all three
// must park a record in the same state, or a record escalated by one is un-parked by
// another. The rationale, the measurement behind it, and why `hold` rather than a
// cleared assignee is what actually ends the loop all live on that constant.
const cappedEscalatedStatus = result.CappedEscalatedStatus

// unassignedAgentName is what the escalation body reports when the record has no
// assignee and no previous_assignee to fall back on. It exists so the park does not
// depend on a live assignee: the section still renders a name field, and a reader can
// tell "we never knew the owner" from a real agent name.
const unassignedAgentName = "(unassigned)"

// isCappedIdle reports whether a task's frontmatter is at or past its trigger cap.
//
// This is the same predicate the executor refuses on (checkTriggerBudget in
// agent-task-executor) expressed through the controller's own helpers, so the sweep
// and the refusal cannot drift: TriggerCapEngaged covers the explicit max_triggers
// and the ref-bearing arm, and MaxTriggers falls back to the lib default of 3.
//
// A count of 0 is excluded on purpose. The result writer keeps the same guard for the
// same reason: a brand-new task that has never spawned must not be escalated
// degenerately just because its cap is small.
func isCappedIdle(fm lib.TaskFrontmatter) bool {
	if !result.TriggerCapEngaged(fm) {
		return false
	}
	count := fm.TriggerCount()
	return count > 0 && count >= fm.MaxTriggers()
}

// escalateCappedIdleTasks rescues tasks the executor refuses forever.
//
// The escalation shipped in v0.22.2/v0.22.3 fires from a *write*, and an idle capped
// record receives none: the executor's checkTriggerBudget writes nothing on the
// refusal path, so no spawn happens, so no job runs, so no result is published. Such
// a record sits at its lifecycle phase with a live assignee and no job indefinitely —
// measured on nuke prod 2026-10-28: five records skipped on every reconcile, and the
// controller never wrote to any of them.
//
// This sweep closes that hole from the side that can see it. It walks the scan
// index (in memory, no extra reads) and escalates every entry that is capped and has
// no live job — the same parked state the result writer produces, so a rescued
// record is indistinguishable from one escalated by a result.
//
// The assignee is deliberately NOT part of the candidate filter. An already-empty
// assignee is the *stuck* shape, not a reason to skip: the executor refuses to spawn
// at the cap, so nothing re-assigns the record, and the restore branch only fires for
// a status in the trigger set — which `hold` removes it from. Requiring a live
// assignee here was half of why such a record looped forever.
//
// Returns how many were escalated and whether any write failed. A failed write is
// reported rather than fatal: the next scan retries, and one unwritable file must not
// stop the others.
func (v *vaultScanner) escalateCappedIdleTasks(ctx context.Context) (int, bool) {
	var paths []string
	seen := make(map[string]struct{})
	for relPath, entry := range v.hashes {
		if !entry.capped {
			continue
		}
		paths = append(paths, relPath)
		seen[relPath] = struct{}{}
	}
	for relPath, entry := range v.pending {
		if !entry.capped {
			continue
		}
		if _, ok := seen[relPath]; ok {
			continue
		}
		paths = append(paths, relPath)
	}
	return v.escalateCappedPaths(ctx, paths)
}

// escalateCappedPaths escalates the given files. Split out from the index walk
// because there are TWO entry points and only one of them is a scan cycle: the
// periodic scanner keeps its candidates in `hashes`, while a trigger-only
// controller (`POLL_INTERVAL=0s`, which is what prod runs) never scans at all —
// it builds its index once at startup and then only consumes commands. Hanging the
// sweep off the scan cycle alone made it dead code on prod, which is where it was
// needed.
//
// Every clause is re-checked inside escalateCappedContent against the on-disk file,
// so a path list computed from a startup snapshot is safe: a record that changed
// since, or that another writer already escalated, is a no-op here.
func (v *vaultScanner) escalateCappedPaths(ctx context.Context, paths []string) (int, bool) {
	escalated := 0
	writeError := false
	for _, relPath := range paths {
		select {
		case <-ctx.Done():
			return escalated, writeError
		default:
		}
		wrote, err := v.escalateCappedTask(ctx, relPath)
		if err != nil {
			glog.Warningf("escalateCappedIdle: %s: %v", relPath, err)
			writeError = true
			continue
		}
		if !wrote {
			continue
		}
		escalated++
		// One line per record, never per pass: this is what makes an escalation
		// attributable to a file. The count alone says something happened; only the
		// path says what, and a record escalated by the periodic sweep is otherwise
		// indistinguishable from one escalated at boot.
		glog.Infof("escalateCappedIdle: escalated %s", relPath)
		// Zero-hash sentinel so a later cycle re-processes the file and publishes
		// the change, with the cleared assignee recorded so the sweep does not
		// re-escalate it before that cycle runs. Only touches an entry that exists:
		// in trigger-only mode the caller's candidates never came from `hashes`.
		if entry, ok := v.hashOf(relPath); ok {
			v.setHash(relPath, fileEntry{
				hash:           [32]byte{},
				taskIdentifier: entry.taskIdentifier,
				assignee:       "",
			})
		}
	}
	return escalated, writeError
}

// escalateCappedTask applies the escalation to one task through the typed
// PATCH-with-body, so the field changes and the appended section land in one
// commit. The transform is still escalateCappedContent, run against the task's
// rendered bytes and then diffed against them — that keeps the escalation's own
// semantics (which fields it clears, when it skips) in exactly one place, and
// sends only the keys it actually changed.
//
// ⚠️ The read MUST be a fresh typed read, not `v.ops.readFile`: that seam serves
// the bytes of the last listing, so a body write landing between listing and patch
// would be silently overwritten when the patch replaces the body. Reading here
// makes the read at write time the API's, which is what the atomic
// read-modify-write provided before the port.
func (v *vaultScanner) escalateCappedTask(ctx context.Context, relPath string) (bool, error) {
	task, readErr := v.client.ReadTask(ctx, taskAddressFromPath(relPath))
	if readErr != nil {
		return false, errors.Wrapf(ctx, readErr, "read capped task")
	}
	current, renderErr := renderTask(ctx, *task)
	if renderErr != nil {
		return false, errors.Wrapf(ctx, renderErr, "render capped task")
	}
	next, changed, terr := escalateCappedContent(ctx, current, libtime.DateTime(time.Now()))
	if terr != nil {
		return false, terr
	}
	if !changed {
		return false, nil
	}
	currentFields, _, splitErr := splitRendered(ctx, current)
	if splitErr != nil {
		return false, errors.Wrapf(ctx, splitErr, "split capped task")
	}
	nextFields, nextBody, splitErr := splitRendered(ctx, next)
	if splitErr != nil {
		return false, errors.Wrapf(ctx, splitErr, "split escalated task")
	}
	taskID := stringValue(currentFields, "task_identifier")
	if taskID == "" {
		// A capped record always carries an identifier, but the fallback keeps the
		// write addressed rather than failing it on a shape the API resolves by name.
		taskID = taskAddressFromPath(relPath)
	}
	if _, err := v.client.PatchTaskWithBody(
		ctx,
		taskID,
		changedFields(currentFields, nextFields),
		nextBody,
	); err != nil {
		return false, errors.Wrapf(ctx, err, "patch escalated task")
	}
	return true, nil
}

// escalateCappedContent applies the escalation to one file's bytes.
//
// Every clause re-reads the frontmatter rather than trusting the index, because this
// runs inside the atomic write against the on-disk content. That is what makes a
// retry safe: the second attempt sees the first attempt's cleared assignee and
// returns unchanged.
//
// A non-empty current_job is a hard skip. The executor refuses to spawn a capped task,
// but a job started before the cap was reached may still be running, and clearing that
// task's assignee mid-run would strand the result it is about to publish.
func escalateCappedContent(
	ctx context.Context,
	current []byte,
	now libtime.DateTime,
) ([]byte, bool, error) {
	frontmatterStr, err := extractFrontmatter(ctx, current)
	if err != nil {
		return nil, false, errors.Wrapf(ctx, err, "extract frontmatter")
	}
	var fmMap map[string]interface{}
	if err := yaml.Unmarshal([]byte(frontmatterStr), &fmMap); err != nil {
		return nil, false, errors.Wrapf(ctx, err, "unmarshal frontmatter")
	}
	fm := lib.TaskFrontmatter(fmMap)
	if !isCappedIdle(fm) {
		return nil, false, nil
	}
	if _, escalatable := cappedIdleStatuses[string(fm.Status())]; !escalatable {
		return nil, false, nil
	}
	if fm.CurrentJob() != "" {
		return nil, false, nil
	}
	agentName := result.ClearAssignee(fm)
	if agentName == "" {
		// An already-unassigned capped record is the shape this sweep exists for, not
		// a reason to skip it. The escalation body wants a name to report, so fall
		// back to the last known owner, then to a placeholder — but the park still
		// happens. Requiring a live assignee here was the second half of why such a
		// record looped forever.
		if previous, ok := fm.String("previous_assignee"); ok && previous != "" {
			agentName = previous
		} else {
			agentName = unassignedAgentName
		}
	}
	// See cappedEscalatedStatus: without this the executor restores the assignee and
	// the scanner re-arms the budget, so the rescue would not survive one tick.
	fm["status"] = cappedEscalatedStatus
	body := extractBody(current)
	if !result.ContainsTriggerCapEscalation(body) {
		body += result.TriggerCapEscalationSection(
			fm.TriggerCount(),
			fm.MaxTriggers(),
			agentName,
			now,
		)
	}
	newFmYAML, err := yaml.Marshal(map[string]interface{}(fm))
	if err != nil {
		return nil, false, errors.Wrapf(ctx, err, "marshal frontmatter")
	}
	return []byte("---\n" + string(newFmYAML) + "---\n" + body), true, nil
}
