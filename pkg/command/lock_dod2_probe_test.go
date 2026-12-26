// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	lib "github.com/bborbe/agent"
	libtime "github.com/bborbe/time"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/lock"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/vaultapi"
)

func dod2TakeLock(t *testing.T, base, taskID, lockID, lockJob string) {
	t.Helper()
	validUntil := time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
	raw, err := json.Marshal(map[string]any{
		"lock_cluster":     "probe",
		"lock_job":         lockJob,
		"lock_id":          lockID,
		"lock_valid_until": validUntil,
		"lock_keys":        []string{"task/" + taskID},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	url := fmt.Sprintf("%s/api/v1/tasks/%s/lock", base, taskID)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("take lock: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	t.Logf("take lock_id=%s lock_job=%s -> %d %s", lockID, lockJob, resp.StatusCode, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("take lock status=%d body=%s", resp.StatusCode, body)
	}
}

// TestLockDod2ControllerEscalation drives the real planning-retry gate with
// LOCK_ENABLED=true against the released vault-api and git-rest on a throwaway
// remote: another job's live lock suppresses the escalation write and COMMENT.
func TestLockDod2ControllerEscalation(t *testing.T) {
	base := strings.TrimRight(os.Getenv("LOCK_DOD2_VAULT_URL"), "/")
	taskID := os.Getenv("LOCK_DOD2_TASK_ID")
	if base == "" || taskID == "" {
		t.Skip("LOCK_DOD2_VAULT_URL/TASK_ID not set; run via hack/lock-dod2-probe.sh")
	}
	dod2TakeLock(t, base, taskID, "lock-other-1", "job-other")

	ctx := context.Background()
	task := &vaultapi.Task{
		ID: taskID,
		Frontmatter: map[string]any{
			"task_identifier":      taskID,
			"task_type":            "pr-review",
			"assignee":             "pr-reviewer-agent",
			"status":               "in_progress",
			"phase":                "planning",
			"planning_retry_count": 3,
			"current_job":          "job-own",
			"repository":           "bborbe/maintainer",
			"pull_request_number":  62,
		},
		Body: "## Objective\n\nreview the pull request\n",
	}
	fakeVault := &mocks.VaultAPIClient{}
	fakeVault.ReadTaskStub = func(context.Context, string) (*vaultapi.Task, error) {
		return task, nil
	}
	fakeVault.PatchTaskWithBodyStub = func(
		context.Context, string, map[string]any, string,
	) (*vaultapi.Task, error) {
		return task, nil
	}
	commenter := &mocks.PRCommenter{}
	gate := command.NewPlanningRetryGate(
		fakeVault,
		"tasks",
		"openclaw",
		libtime.NewCurrentDateTime(),
		commenter,
		metrics.New(),
		nil,
		lock.NewClient(base, "", "agent-task-controller"),
		true,
	)
	lockedBefore := testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("locked"))
	req := lib.Task{
		TaskIdentifier: lib.TaskIdentifier(taskID),
		Frontmatter: lib.TaskFrontmatter{
			"task_type": "pr-review",
			"phase":     "planning",
			"assignee":  "pr-reviewer-agent",
		},
		Content: lib.TaskContent("## Result\nStatus: failed\nMessage: boom\n"),
	}
	handled, err := gate.Handle(ctx, req)
	lockedAfter := testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues("locked"))
	t.Logf(
		"controller escalation: handled=%v err=%v patchCalls=%d commentCalls=%d lockedMetricDelta=%.0f",
		handled, err, fakeVault.PatchTaskWithBodyCallCount(),
		commenter.PostCommentCallCount(), lockedAfter-lockedBefore,
	)
	if err != nil {
		t.Fatalf("Handle error: %v", err)
	}
	if !handled {
		t.Fatalf("Handle handled=false, want true")
	}
	if fakeVault.PatchTaskWithBodyCallCount() != 0 {
		t.Fatalf("escalation write happened: patchCalls=%d", fakeVault.PatchTaskWithBodyCallCount())
	}
	if commenter.PostCommentCallCount() != 0 {
		t.Fatalf("escalation COMMENT happened: commentCalls=%d", commenter.PostCommentCallCount())
	}
	if lockedAfter-lockedBefore != 1 {
		t.Fatalf("locked metric delta=%.0f, want 1", lockedAfter-lockedBefore)
	}
}
