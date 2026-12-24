// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	lib "github.com/bborbe/agent"
	libtime "github.com/bborbe/time"
	libtimemocks "github.com/bborbe/time/mocks"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/lock"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/vaultapi"
)

const testGatewaySecret = "super-secret-gateway"

// eventLog records the order of check, write and comment events so a spec can
// prove the pre-effect check runs before the escalation write and COMMENT.
type eventLog struct {
	mu    sync.Mutex
	items []string
}

func (l *eventLog) add(item string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = append(l.items, item)
}

func (l *eventLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.items))
	copy(out, l.items)
	return out
}

type lockResponse struct {
	status int
	body   string
	delay  time.Duration
}

type lockRequestRecord struct {
	method   string
	path     string
	rawQuery string
	header   http.Header
}

type lockServerState struct {
	mu       sync.Mutex
	response lockResponse
	requests []lockRequestRecord
	events   *eventLog
}

func (s *lockServerState) set(response lockResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.response = response
}

func (s *lockServerState) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *lockServerState) requestsSnapshot() []lockRequestRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]lockRequestRecord, len(s.requests))
	copy(out, s.requests)
	return out
}

func (s *lockServerState) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, lockRequestRecord{
			method:   req.Method,
			path:     req.URL.Path,
			rawQuery: req.URL.RawQuery,
			header:   req.Header.Clone(),
		})
		resp := s.response
		s.mu.Unlock()
		if s.events != nil {
			s.events.add("check")
		}
		if resp.delay > 0 {
			select {
			case <-time.After(resp.delay):
			case <-req.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.status)
		_, _ = w.Write([]byte(resp.body))
	})
}

func lockBody(lockID, lockJob, validUntil string) string {
	raw, _ := json.Marshal(map[string]string{
		"task_id":          "pr-123",
		"path":             "tasks/pr-123.md",
		"lock_id":          lockID,
		"lock_valid_until": validUntil,
		"lock_job":         lockJob,
		"status":           "in_progress",
		"phase":            "planning",
		"head_sha":         "deadbeef",
	})
	return string(raw)
}

var _ = Describe("PlanningRetryGate Lock fields", func() {
	var (
		ctx           context.Context
		tmpDir        string
		taskDir       string
		fakeVault     *mocks.VaultAPIClient
		fakeCommenter *mocks.PRCommenter
		gate          command.PlanningRetryGate
	)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "planning-retry-lock-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0700)).To(Succeed())
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		fakeCommenter = &mocks.PRCommenter{}
		clock := &libtimemocks.CurrentDateTimeGetter{}
		clock.NowReturns(libtime.DateTime(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)))
		gate = command.NewPlanningRetryGate(
			fakeVault,
			taskDir,
			"openclaw",
			clock,
			fakeCommenter,
			metrics.New(),
			nil,
			nil,
			false,
		)
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	seed := func(content string) {
		Expect(os.WriteFile(
			filepath.Join(tmpDir, taskDir, "pr-123.md"),
			[]byte(content),
			0600,
		)).To(Succeed())
	}

	readFrontmatter := func() map[string]interface{} {
		raw, err := os.ReadFile(filepath.Join(tmpDir, taskDir, "pr-123.md"))
		Expect(err).NotTo(HaveOccurred())
		s := string(raw)
		Expect(s).To(HavePrefix("---\n"))
		before, _, found := strings.Cut(s[4:], "\n---\n")
		Expect(found).To(BeTrue())
		var fm map[string]interface{}
		Expect(yaml.Unmarshal([]byte(before), &fm)).To(Succeed())
		return fm
	}

	expectLockFieldsPreserved := func(fm map[string]interface{}) {
		Expect(fm["lock_cluster"]).To(Equal("six"))
		Expect(fm["lock_job"]).To(Equal("job-current"))
		Expect(fm["lock_id"]).To(Equal("lock-current"))
		Expect(fm["lock_valid_until"]).To(
			Equal(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
		)
		Expect(fm["lock_keys"]).To(ConsistOf("lock_cluster", "lock_id"))
	}

	req := lib.Task{
		TaskIdentifier: lib.TaskIdentifier("pr-123"),
		Frontmatter: lib.TaskFrontmatter{
			"task_type": "pr-review",
			"phase":     "planning",
			"assignee":  "pr-reviewer-agent",
		},
		Content: lib.TaskContent("## Result\nStatus: failed\nMessage: boom\n"),
	}

	It("keeps the five Lock fields unchanged after the retry write", func() {
		seed(
			"---\n" +
				"task_identifier: pr-123\n" +
				"task_type: pr-review\n" +
				"assignee: pr-reviewer-agent\n" +
				"status: in_progress\n" +
				"phase: planning\n" +
				"planning_retry_count: 0\n" +
				"lock_cluster: six\n" +
				"lock_job: job-current\n" +
				"lock_id: lock-current\n" +
				"lock_valid_until: 2026-12-24T12:00:00Z\n" +
				"lock_keys:\n" +
				"  - lock_cluster\n" +
				"  - lock_id\n" +
				"---\n" +
				"## Objective\n\nreview the PR\n",
		)

		handled, err := gate.Handle(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))

		fm := readFrontmatter()
		Expect(fm["planning_retry_count"]).To(BeNumerically("==", 1))
		expectLockFieldsPreserved(fm)
	})

	It("keeps the five Lock fields unchanged after the escalation write", func() {
		seed(
			"---\n" +
				"task_identifier: pr-123\n" +
				"task_type: pr-review\n" +
				"assignee: pr-reviewer-agent\n" +
				"status: in_progress\n" +
				"phase: planning\n" +
				"planning_retry_count: 3\n" +
				"lock_cluster: six\n" +
				"lock_job: job-current\n" +
				"lock_id: lock-current\n" +
				"lock_valid_until: 2026-12-24T12:00:00Z\n" +
				"lock_keys:\n" +
				"  - lock_cluster\n" +
				"  - lock_id\n" +
				"---\n" +
				"## Objective\n\nreview the PR\n",
		)

		handled, err := gate.Handle(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))

		fm := readFrontmatter()
		Expect(fm["phase"]).To(Equal("human_review"))
		expectLockFieldsPreserved(fm)
	})
})

var _ = Describe("LockCheck pre-effect", func() {
	var (
		ctx           context.Context
		tmpDir        string
		taskDir       string
		fakeVault     *mocks.VaultAPIClient
		fakeCommenter *mocks.PRCommenter
		clockVal      *libtimemocks.CurrentDateTimeGetter
		lockState     *lockServerState
		lockSrv       *httptest.Server
		events        *eventLog
		gate          command.PlanningRetryGate
		readErr       error
		patchErr      error
		commentErr    error
		t0            time.Time
		newGate       func(lock.Client, bool) command.PlanningRetryGate
		setClock      func(time.Duration)
		seedTask      func(map[string]any, string)
		buildFailed   func() lib.Task
		checkSnapshot func() map[string]float64
		retrySnapshot func() map[string]float64
		checkDelta    func(map[string]float64, string) float64
		retryDelta    func(map[string]float64, string) float64
	)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "planning-retry-lockcheck-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0700)).To(Succeed())
		readErr = nil
		patchErr = nil
		commentErr = nil
		t0 = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

		events = &eventLog{}
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		baseRead := fakeVault.ReadTaskStub
		fakeVault.ReadTaskStub = func(
			readCtx context.Context,
			id string,
		) (*vaultapi.Task, error) {
			if readErr != nil {
				return nil, readErr
			}
			return baseRead(readCtx, id)
		}
		basePatch := fakeVault.PatchTaskWithBodyStub
		fakeVault.PatchTaskWithBodyStub = func(
			patchCtx context.Context,
			id string,
			fields map[string]any,
			body string,
		) (*vaultapi.Task, error) {
			events.add("write")
			if patchErr != nil {
				return nil, patchErr
			}
			return basePatch(patchCtx, id, fields, body)
		}

		fakeCommenter = &mocks.PRCommenter{}
		fakeCommenter.PostCommentStub = func(
			_ context.Context,
			_ lib.TaskFrontmatter,
			_ string,
		) error {
			events.add("comment")
			return commentErr
		}

		clockVal = &libtimemocks.CurrentDateTimeGetter{}
		clockVal.NowReturns(libtime.DateTime(t0))
		lockState = &lockServerState{
			response: lockResponse{status: http.StatusOK, body: lockBody("", "", "")},
			events:   events,
		}
		lockSrv = httptest.NewServer(lockState.handler())

		newGate = func(lockClient lock.Client, lockEnabled bool) command.PlanningRetryGate {
			return command.NewPlanningRetryGate(
				fakeVault,
				taskDir,
				"openclaw",
				clockVal,
				fakeCommenter,
				metrics.New(),
				nil,
				lockClient,
				lockEnabled,
			)
		}
		gate = newGate(
			lock.NewClient(lockSrv.URL, testGatewaySecret, "agent-task-controller"),
			true,
		)

		setClock = func(offset time.Duration) {
			clockVal.NowReturns(libtime.DateTime(t0.Add(offset)))
		}
		seedTask = func(overrides map[string]any, body string) {
			fm := map[string]any{
				"task_identifier":      "pr-123",
				"task_type":            "pr-review",
				"assignee":             "pr-reviewer-agent",
				"status":               "in_progress",
				"phase":                "planning",
				"planning_retry_count": 3,
				"repository":           "bborbe/maintainer",
				"pull_request_number":  62,
			}
			for key, value := range overrides {
				fm[key] = value
			}
			raw, marshalErr := yaml.Marshal(fm)
			Expect(marshalErr).NotTo(HaveOccurred())
			Expect(os.WriteFile(
				filepath.Join(tmpDir, taskDir, "pr-123.md"),
				[]byte("---\n"+string(raw)+"---\n"+body),
				0600,
			)).To(Succeed())
		}
		buildFailed = func() lib.Task {
			return lib.Task{
				TaskIdentifier: lib.TaskIdentifier("pr-123"),
				Frontmatter: lib.TaskFrontmatter{
					"task_type": "pr-review",
					"phase":     "planning",
					"assignee":  "pr-reviewer-agent",
				},
				Content: lib.TaskContent("## Result\nStatus: failed\nMessage: boom\n"),
			}
		}
		checkSnapshot = func() map[string]float64 {
			return map[string]float64{
				"free":    testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("free")),
				"own_job": testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("own_job")),
				"locked":  testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("locked")),
				"error":   testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("error")),
			}
		}
		retrySnapshot = func() map[string]float64 {
			return map[string]float64{
				"retried": testutil.ToFloat64(
					metrics.LockCheckRetryTotal.WithLabelValues("retried"),
				),
				"succeeded": testutil.ToFloat64(
					metrics.LockCheckRetryTotal.WithLabelValues("succeeded"),
				),
				"exhausted": testutil.ToFloat64(
					metrics.LockCheckRetryTotal.WithLabelValues("exhausted"),
				),
			}
		}
		checkDelta = func(before map[string]float64, result string) float64 {
			return testutil.ToFloat64(
				metrics.LockCheckTotal.WithLabelValues(result),
			) - before[result]
		}
		retryDelta = func(before map[string]float64, result string) float64 {
			return testutil.ToFloat64(
				metrics.LockCheckRetryTotal.WithLabelValues(result),
			) - before[result]
		}
	})

	AfterEach(func() {
		lockSrv.Close()
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	readPhase := func() string {
		task, err := readFSTask(filepath.Join(tmpDir, taskDir), "pr-123")
		Expect(err).NotTo(HaveOccurred())
		phase, _ := lib.TaskFrontmatter(task.Frontmatter).String("phase")
		return phase
	}

	DescribeTable("check branches",
		func(tc struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}) {
			overrides := map[string]any{}
			if tc.currentJob != "" {
				overrides["current_job"] = tc.currentJob
			}
			seedTask(overrides, "## Objective\n\nreview the PR\n")
			body := lockBody(tc.lockID, tc.lockJob, tc.validUntil)
			if tc.status != http.StatusOK {
				body = `{"error":"test"}`
			}
			lockState.set(lockResponse{status: tc.status, body: body})
			beforeCheck := checkSnapshot()
			beforeRetry := retrySnapshot()

			logOutput := captureGlogWarnings(func() {
				handled, err := gate.Handle(ctx, buildFailed())
				Expect(err).NotTo(HaveOccurred())
				Expect(handled).To(BeTrue())
			})

			Expect(lockState.requestCount()).To(Equal(1))
			Expect(checkDelta(beforeCheck, tc.wantMetric)).To(Equal(1.0))
			if tc.wantEvent != "" {
				Expect(logOutput).To(ContainSubstring(tc.wantEvent))
			} else {
				Expect(logOutput).NotTo(ContainSubstring("event=lock_check_"))
			}
			Expect(logOutput).NotTo(ContainSubstring(testGatewaySecret))

			if tc.wantWrite {
				Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
				Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
				Expect(readPhase()).To(Equal("human_review"))
				Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
				setClock(time.Minute)
				gate.RetryPending(ctx)
				Expect(lockState.requestCount()).To(Equal(1))
				return
			}

			Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
			Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
			Expect(readPhase()).To(Equal("planning"))
			Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
			Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))

			// The suppression scheduled a pending retry due in one minute.
			setClock(time.Minute)
			lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
			gate.RetryPending(ctx)
			Expect(lockState.requestCount()).To(Equal(2))
			Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
			Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
			Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))
			Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
		},
		Entry("free (no lock) proceeds", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{name: "free", status: http.StatusOK, wantWrite: true, wantMetric: "free"}),
		Entry("own_job (live lock held by current job) proceeds", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "own_job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-current",
			validUntil: "2026-07-01T12:10:00Z",
			currentJob: "job-current",
			wantWrite:  true,
			wantMetric: "own_job",
		}),
		Entry("locked by another job suppresses", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "locked other job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-other",
			validUntil: "2026-07-01T12:10:00Z",
			currentJob: "job-current",
			wantMetric: "locked",
			wantEvent:  "event=lock_check_skipped task=pr-123 lock_job=job-other",
		}),
		Entry("locked with empty lock_job suppresses", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "locked empty lock_job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "",
			validUntil: "2026-07-01T12:10:00Z",
			currentJob: "job-current",
			wantMetric: "locked",
			wantEvent:  "event=lock_check_skipped task=pr-123 lock_job=",
		}),
		Entry("locked with empty current_job suppresses", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "locked empty current_job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-other",
			validUntil: "2026-07-01T12:10:00Z",
			currentJob: "",
			wantMetric: "locked",
			wantEvent:  "event=lock_check_skipped task=pr-123 lock_job=job-other",
		}),
		Entry("expired lock proceeds as free", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "expired",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-other",
			validUntil: "2026-07-01T11:00:00Z",
			currentJob: "",
			wantWrite:  true,
			wantMetric: "free",
		}),
		Entry("unparseable valid_until with own job proceeds", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "unparseable own job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-current",
			validUntil: "not-a-timestamp",
			currentJob: "job-current",
			wantWrite:  true,
			wantMetric: "own_job",
		}),
		Entry("unparseable valid_until with another job suppresses", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "unparseable other job",
			status:     http.StatusOK,
			lockID:     "lock-1",
			lockJob:    "job-other",
			validUntil: "not-a-timestamp",
			currentJob: "job-current",
			wantMetric: "locked",
			wantEvent:  "event=lock_check_skipped task=pr-123 lock_job=job-other",
		}),
		Entry("503 fails closed", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "503",
			status:     http.StatusServiceUnavailable,
			wantMetric: "error",
			wantEvent:  "event=lock_check_failed task=pr-123",
		}),
		Entry("404 fails closed", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "404",
			status:     http.StatusNotFound,
			wantMetric: "error",
			wantEvent:  "event=lock_check_failed task=pr-123",
		}),
		Entry("429 fails closed", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "429",
			status:     http.StatusTooManyRequests,
			wantMetric: "error",
			wantEvent:  "event=lock_check_failed task=pr-123",
		}),
		Entry("unexpected status fails closed", struct {
			name       string
			status     int
			lockID     string
			lockJob    string
			validUntil string
			currentJob string
			wantWrite  bool
			wantMetric string
			wantEvent  string
		}{
			name:       "418",
			status:     http.StatusTeapot,
			wantMetric: "error",
			wantEvent:  "event=lock_check_failed task=pr-123",
		}),
	)

	It("fails closed on a check timeout", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(lockResponse{
			status: http.StatusOK,
			body:   lockBody("", "", ""),
			delay:  300 * time.Millisecond,
		})
		slowGate := newGate(
			lock.NewClientWithTimeout(
				lockSrv.URL,
				testGatewaySecret,
				"agent-task-controller",
				50*time.Millisecond,
			),
			true,
		)
		beforeCheck := checkSnapshot()
		beforeRetry := retrySnapshot()
		logOutput := captureGlogWarnings(func() {
			handled, err := slowGate.Handle(ctx, buildFailed())
			Expect(err).NotTo(HaveOccurred())
			Expect(handled).To(BeTrue())
		})
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(checkDelta(beforeCheck, "error")).To(Equal(1.0))
		Expect(logOutput).To(ContainSubstring("event=lock_check_failed task=pr-123"))
		Expect(logOutput).NotTo(ContainSubstring(testGatewaySecret))

		setClock(time.Minute)
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		slowGate.RetryPending(ctx)
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
	})

	It("fails closed on an unreachable lock server", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		deadSrv := httptest.NewServer(lockState.handler())
		deadURL := deadSrv.URL
		deadSrv.Close()
		deadGate := newGate(
			lock.NewClient(deadURL, testGatewaySecret, "agent-task-controller"),
			true,
		)
		beforeCheck := checkSnapshot()
		logOutput := captureGlogWarnings(func() {
			handled, err := deadGate.Handle(ctx, buildFailed())
			Expect(err).NotTo(HaveOccurred())
			Expect(handled).To(BeTrue())
		})
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(checkDelta(beforeCheck, "error")).To(Equal(1.0))
		Expect(logOutput).To(ContainSubstring("event=lock_check_failed task=pr-123"))
		Expect(logOutput).NotTo(ContainSubstring(testGatewaySecret))
	})

	It("sends the check before the write and COMMENT, addressed by the task id", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		beforeCheck := checkSnapshot()
		logOutput := captureGlogWarnings(func() {
			handled, err := gate.Handle(ctx, buildFailed())
			Expect(err).NotTo(HaveOccurred())
			Expect(handled).To(BeTrue())
		})
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))

		requests := lockState.requestsSnapshot()
		Expect(requests).To(HaveLen(1))
		Expect(requests[0].method).To(Equal(http.MethodGet))
		Expect(requests[0].path).To(Equal("/api/v1/tasks/pr-123/lock"))
		Expect(requests[0].rawQuery).To(Equal(""))
		Expect(requests[0].header.Get("X-Gateway-Secret")).To(Equal(testGatewaySecret))
		for key := range requests[0].header {
			Expect(strings.ToLower(key)).NotTo(ContainSubstring("lock"))
		}
		Expect(events.snapshot()).To(Equal([]string{"check", "write", "comment"}))
		Expect(logOutput).NotTo(ContainSubstring(testGatewaySecret))

		_, _, fields, _ := fakeVault.PatchTaskWithBodyArgsForCall(0)
		for key := range fields {
			Expect(strings.HasPrefix(key, "lock_")).To(BeFalse())
		}
	})

	It("does nothing when LOCK_ENABLED is false", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		disabledGate := newGate(
			lock.NewClient(lockSrv.URL, testGatewaySecret, "agent-task-controller"),
			false,
		)
		beforeCheck := checkSnapshot()
		beforeRetry := retrySnapshot()
		handled, err := disabledGate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(readPhase()).To(Equal("human_review"))
		for _, result := range []string{"free", "own_job", "locked", "error"} {
			Expect(checkDelta(beforeCheck, result)).To(Equal(0.0))
		}
		for _, result := range []string{"retried", "succeeded", "exhausted"} {
			Expect(retryDelta(beforeRetry, result)).To(Equal(0.0))
		}
		disabledGate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(0))
	})

	It("retries at +1 minute and succeeds at +3 minutes after a free answer", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		beforeCheck := checkSnapshot()
		beforeRetry := retrySnapshot()
		beforeExhausted := testutil.ToFloat64(
			metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
		)

		handled, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(checkDelta(beforeCheck, "error")).To(Equal(1.0))

		// Not due at t0.
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))

		setClock(time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(2))
		Expect(checkDelta(beforeCheck, "error")).To(Equal(2.0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(1.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(0.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))

		setClock(3 * time.Minute)
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(3))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(1.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(0.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(
			testutil.ToFloat64(
				metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
			) - beforeExhausted,
		).To(Equal(1.0))

		task, readTaskErr := readFSTask(filepath.Join(tmpDir, taskDir), "pr-123")
		Expect(readTaskErr).NotTo(HaveOccurred())
		Expect(task.Body).To(ContainSubstring("retry 3/3:"))

		setClock(4 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(3))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
	})

	It("exhausts after 8 retry passes within the 60-minute window", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		beforeCheck := checkSnapshot()
		beforeRetry := retrySnapshot()
		beforeExhausted := testutil.ToFloat64(
			metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
		)

		handled, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(1))

		offsets := []int{1, 3, 7, 15, 25, 35, 45, 55}
		for i, minutes := range offsets {
			setClock(time.Duration(minutes) * time.Minute)
			var output string
			if minutes == 55 {
				output = captureGlogWarnings(func() { gate.RetryPending(ctx) })
			} else {
				gate.RetryPending(ctx)
			}
			Expect(lockState.requestCount()).To(Equal(1 + i + 1))
			Expect(retryDelta(beforeRetry, "retried")).To(Equal(float64(i + 1)))
			if minutes == 55 {
				Expect(output).To(ContainSubstring("event=lock_check_retry_exhausted task=pr-123"))
			}
		}
		Expect(lockState.requestCount()).To(Equal(9))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(8.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))
		Expect(checkDelta(beforeCheck, "error")).To(Equal(9.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(
			testutil.ToFloat64(
				metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
			) - beforeExhausted,
		).To(Equal(0.0))

		setClock(65 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(9))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(8.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
	})

	It("drops a pending retry whose fresh read is no longer in planning", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()

		seedTask(
			map[string]any{"phase": "execution"},
			"## Objective\n\nreview the PR\n",
		)
		setClock(time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))

		setClock(2 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))
	})

	It("drops a pending retry whose body already carries an earlier escalation marker", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()

		seedTask(
			nil,
			"## Objective\n\nreview the PR\n\n## Progress\n\n- retry 1/3: boom at 2026-07-01T10:00:00Z\n- retry 2/3: boom at 2026-07-01T11:00:00Z\n- retry 3/3: boom at 2026-07-01T12:00:00Z\nretry 3/3: earlier escalation at 2026-07-01T13:00:00Z\n",
		)
		setClock(time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))

		setClock(2 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))
	})

	It("keeps a pending retry whose body carries only the third retry bullet", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()
		beforeCheck := checkSnapshot()
		beforeExhausted := testutil.ToFloat64(
			metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
		)

		seedTask(
			nil,
			"## Objective\n\nreview the PR\n\n## Progress\n\n- retry 1/3: boom at 2026-07-01T10:00:00Z\n- retry 2/3: boom at 2026-07-01T11:00:00Z\n- retry 3/3: boom at 2026-07-01T12:00:00Z\n",
		)
		setClock(time.Minute)
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(2))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
		Expect(
			testutil.ToFloat64(
				metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
			) - beforeExhausted,
		).To(Equal(1.0))
	})

	It("treats a nil lock client as a check error and exhausts the pending retry", func() {
		nilGate := newGate(nil, true)
		seedTask(nil, "## Objective\n\nreview the PR\n")
		beforeRetry := retrySnapshot()
		handled, err := nilGate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))

		for _, minutes := range []int{1, 3, 7, 15, 25, 35, 45, 55} {
			setClock(time.Duration(minutes) * time.Minute)
			nilGate.RetryPending(ctx)
		}
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
	})

	It("keeps a pending retry when the fresh read fails", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		beforeRetry := retrySnapshot()
		beforeCheck := checkSnapshot()

		setClock(time.Minute)
		readErr = errors.New("read boom")
		logOutput := captureGlogWarnings(func() { gate.RetryPending(ctx) })
		Expect(logOutput).To(ContainSubstring("event=lock_check_retry_read_failed task=pr-123"))
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))

		readErr = nil
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		setClock(3 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(2))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
	})

	It("exhausts after 8 retry passes when the fresh read keeps failing", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()
		readErr = errors.New("read boom")
		defer func() { readErr = nil }()

		offsets := []int{1, 3, 7, 15, 25, 35, 45, 55}
		for _, minutes := range offsets {
			setClock(time.Duration(minutes) * time.Minute)
			var output string
			if minutes == 55 {
				output = captureGlogWarnings(func() { gate.RetryPending(ctx) })
				Expect(output).To(
					ContainSubstring("event=lock_check_retry_exhausted task=pr-123"),
				)
			} else {
				gate.RetryPending(ctx)
			}
		}
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))

		setClock(65 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
	})

	It("exhausts after 8 retry passes when the escalation write keeps failing", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		patchErr = errors.New("patch boom")
		defer func() { patchErr = nil }()

		offsets := []int{1, 3, 7, 15, 25, 35, 45, 55}
		for i, minutes := range offsets {
			setClock(time.Duration(minutes) * time.Minute)
			var output string
			if minutes == 55 {
				output = captureGlogWarnings(func() { gate.RetryPending(ctx) })
				Expect(output).To(
					ContainSubstring("event=lock_check_retry_exhausted task=pr-123"),
				)
			} else {
				gate.RetryPending(ctx)
			}
			Expect(lockState.requestCount()).To(Equal(2 + i))
		}
		Expect(lockState.requestCount()).To(Equal(9))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(8))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))

		setClock(65 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(9))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
	})

	It("keeps a pending retry when the escalation write fails", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		_, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		beforeRetry := retrySnapshot()
		beforeCheck := checkSnapshot()
		beforeExhausted := testutil.ToFloat64(
			metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
		)

		setClock(time.Minute)
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		patchErr = errors.New("patch boom")
		logOutput := captureGlogWarnings(func() { gate.RetryPending(ctx) })
		Expect(logOutput).To(ContainSubstring("event=lock_check_retry_write_failed task=pr-123"))
		Expect(lockState.requestCount()).To(Equal(2))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(1.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(0.0))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(0.0))
		Expect(
			testutil.ToFloat64(
				metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
			) - beforeExhausted,
		).To(Equal(0.0))

		patchErr = nil
		setClock(3 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(3))
		Expect(checkDelta(beforeCheck, "free")).To(Equal(2.0))
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(2))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
		Expect(
			testutil.ToFloat64(
				metrics.PlanningRetryTotal.WithLabelValues("exhausted"),
			) - beforeExhausted,
		).To(Equal(1.0))
	})

	It("keeps the existing entry on a second suppression", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(lockResponse{
			status: http.StatusOK,
			body:   lockBody("lock-1", "job-other", "2026-07-01T14:00:00Z"),
		})
		beforeRetry := retrySnapshot()

		handled, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(1))

		setClock(time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(2))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(1.0))

		setClock(50 * time.Minute)
		handled, err = gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(3))

		// nextAttemptAt stayed t0+3 and attempt stayed 1, so at t0+50 the entry
		// is due (not reset to t0+51) and the next due is t0+54 (not t0+52).
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(4))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(2.0))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(0))

		setClock(52 * time.Minute)
		gate.RetryPending(ctx)
		Expect(lockState.requestCount()).To(Equal(4))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(2.0))

		// t0+54: attempt 3, next t0+62 > initial t0+60 -> exhausted.
		setClock(54 * time.Minute)
		logOutput := captureGlogWarnings(func() { gate.RetryPending(ctx) })
		Expect(lockState.requestCount()).To(Equal(5))
		Expect(retryDelta(beforeRetry, "retried")).To(Equal(3.0))
		Expect(retryDelta(beforeRetry, "exhausted")).To(Equal(1.0))
		Expect(logOutput).To(ContainSubstring("event=lock_check_retry_exhausted task=pr-123"))
	})

	It("RunRetryLoop ticks and stops on context cancel", func() {
		seedTask(nil, "## Objective\n\nreview the PR\n")
		lockState.set(
			lockResponse{status: http.StatusServiceUnavailable, body: `{"error":"unavailable"}`},
		)
		handled, err := gate.Handle(ctx, buildFailed())
		Expect(err).NotTo(HaveOccurred())
		Expect(handled).To(BeTrue())
		Expect(lockState.requestCount()).To(Equal(1))
		beforeRetry := retrySnapshot()

		setClock(time.Minute)
		lockState.set(lockResponse{status: http.StatusOK, body: lockBody("", "", "")})
		loopCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- gate.RunRetryLoop(loopCtx, 10*time.Millisecond)
		}()

		Eventually(
			fakeCommenter.PostCommentCallCount,
			time.Second,
			5*time.Millisecond,
		).Should(Equal(1))
		cancel()
		var loopErr error
		Eventually(func() bool {
			select {
			case loopErr = <-done:
				return true
			default:
				return false
			}
		}, time.Second, 5*time.Millisecond).Should(BeTrue())
		Expect(loopErr).NotTo(HaveOccurred())
		Expect(fakeVault.PatchTaskWithBodyCallCount()).To(Equal(1))
		Expect(fakeCommenter.PostCommentCallCount()).To(Equal(1))
		Expect(retryDelta(beforeRetry, "succeeded")).To(Equal(1.0))
	})
})
