// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	lib "github.com/bborbe/agent"
	task "github.com/bborbe/agent/command/task"
	"github.com/bborbe/cqrs/base"
	"github.com/bborbe/cqrs/cdb"
	libtime "github.com/bborbe/time"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

var _ = Describe("UpdateFrontmatter Lock fields", func() {
	var (
		ctx       context.Context
		tmpDir    string
		taskDir   string
		fakeVault *mocks.VaultAPIClient
		executor  cdb.CommandObjectExecutorTx
		schemaID  cdb.SchemaID
	)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "update-lock-test-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		executor = command.NewUpdateFrontmatterExecutor(
			fakeVault,
			"openclaw",
			libtime.NewCurrentDateTime(),
			metrics.New(),
			nil,
			nil,
		)
		schemaID = cdb.SchemaID{Group: "agent", Kind: "task", Version: "v1"}
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	writeTaskFile := func(content string) {
		Expect(os.WriteFile(
			filepath.Join(tmpDir, taskDir, "task.md"),
			[]byte(content),
			0600,
		)).To(Succeed())
	}

	parseFrontmatter := func() map[string]interface{} {
		content, err := os.ReadFile(filepath.Join(tmpDir, taskDir, "task.md"))
		Expect(err).NotTo(HaveOccurred())
		s := string(content)
		Expect(s).To(HavePrefix("---\n"))
		before, _, found := strings.Cut(s[4:], "\n---\n")
		Expect(found).To(BeTrue())
		var fm map[string]interface{}
		Expect(yaml.Unmarshal([]byte(before), &fm)).To(Succeed())
		return fm
	}

	buildCmdObj := func(cmd task.UpdateFrontmatterCommand) cdb.CommandObject {
		event, err := base.ParseEvent(ctx, cmd)
		Expect(err).NotTo(HaveOccurred())
		return cdb.CommandObject{
			Command: base.Command{
				RequestID: base.NewRequestID(),
				Operation: command.UpdateFrontmatterCommandOperation,
				Initiator: "test",
				Data:      event,
			},
			SchemaID: schemaID,
		}
	}

	DescribeTable(
		"drops a named Lock field, logs the drop, and still lands the other updates",
		func(field string) {
			writeTaskFile(
				"---\ntask_identifier: lock-update-uuid\nstatus: in_progress\nphase: ai_review\ntarget_vault: openclaw\n---\nbody\n",
			)
			cmd := buildCmdObj(task.UpdateFrontmatterCommand{
				TaskIdentifier: lib.TaskIdentifier("lock-update-uuid"),
				Updates: lib.TaskFrontmatter{
					field:   "spoofed",
					"phase": "done",
				},
			})
			var err error
			captured := captureGlogInfo(func() {
				_, _, err = executor.HandleCommand(ctx, nil, cmd)
			})
			Expect(err).NotTo(HaveOccurred())

			Expect(fakeVault.PatchTaskCallCount()).To(Equal(1))
			_, _, fields := fakeVault.PatchTaskArgsForCall(0)
			Expect(fields).To(HaveKeyWithValue("phase", "done"))
			Expect(fields).NotTo(HaveKey(field))
			Expect(fields).To(Equal(map[string]any{"phase": "done"}))
			Expect(parseFrontmatter()["phase"]).To(Equal("done"))
			Expect(captured).To(
				ContainSubstring("event=lock_field_dropped task=lock-update-uuid field=" + field),
			)
		},
		Entry("lock_cluster", "lock_cluster"),
		Entry("lock_job", "lock_job"),
		Entry("lock_id", "lock_id"),
		Entry("lock_valid_until", "lock_valid_until"),
		Entry("lock_keys", "lock_keys"),
	)

	It("drops a Lock-only update with no PATCH and logs the drop", func() {
		writeTaskFile(
			"---\ntask_identifier: lock-only-uuid\nstatus: in_progress\nphase: ai_review\ntarget_vault: openclaw\n---\nbody\n",
		)
		cmd := buildCmdObj(task.UpdateFrontmatterCommand{
			TaskIdentifier: lib.TaskIdentifier("lock-only-uuid"),
			Updates:        lib.TaskFrontmatter{"lock_id": "spoofed"},
		})
		var err error
		captured := captureGlogInfo(func() {
			_, _, err = executor.HandleCommand(ctx, nil, cmd)
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fakeVault.PatchTaskCallCount()).To(Equal(0))
		Expect(fakeVault.PutBodyCallCount()).To(Equal(0))
		Expect(captured).To(
			ContainSubstring("event=lock_field_dropped task=lock-only-uuid field=lock_id"),
		)
	})
})
