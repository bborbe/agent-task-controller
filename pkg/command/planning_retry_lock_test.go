// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	lib "github.com/bborbe/agent"
	libtime "github.com/bborbe/time"
	libtimemocks "github.com/bborbe/time/mocks"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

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
