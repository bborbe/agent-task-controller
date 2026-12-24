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

var _ = Describe("CompleteTask Lock fields", func() {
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
		tmpDir, err = os.MkdirTemp("", "complete-lock-test-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		executor = command.NewCompleteTaskExecutor(
			fakeVault,
			"openclaw",
			libtime.NewCurrentDateTime(),
			metrics.New(),
		)
		schemaID = cdb.SchemaID{Group: "agent", Kind: "task", Version: "v1"}
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	buildCmdObj := func(cmd task.CompleteCommand) cdb.CommandObject {
		event, err := base.ParseEvent(ctx, cmd)
		Expect(err).NotTo(HaveOccurred())
		return cdb.CommandObject{
			Command: base.Command{
				RequestID: base.NewRequestID(),
				Operation: command.CompleteTaskCommandOperation,
				Initiator: "test",
				Data:      event,
			},
			SchemaID: schemaID,
		}
	}

	It("keeps the five Lock fields unchanged after complete-task", func() {
		taskFile := filepath.Join(tmpDir, taskDir, "lock-complete.md")
		Expect(os.WriteFile(
			taskFile,
			[]byte(
				"---\n"+
					"task_identifier: lock-complete-uuid\n"+
					"status: next\n"+
					"lock_cluster: six\n"+
					"lock_job: job-current\n"+
					"lock_id: lock-current\n"+
					"lock_valid_until: 2026-12-24T12:00:00Z\n"+
					"lock_keys:\n"+
					"  - lock_cluster\n"+
					"  - lock_id\n"+
					"---\n"+
					"body\n",
			),
			0600,
		)).To(Succeed())

		_, _, err := executor.HandleCommand(
			ctx,
			nil,
			buildCmdObj(task.CompleteCommand{
				TaskIdentifier: lib.TaskIdentifier("lock-complete-uuid"),
				RecoverySHA:    "0123456789abcdef0123456789abcdef01234567",
			}),
		)
		Expect(err).NotTo(HaveOccurred())

		raw, readErr := os.ReadFile(taskFile)
		Expect(readErr).NotTo(HaveOccurred())
		s := string(raw)
		Expect(s).To(HavePrefix("---\n"))
		before, _, found := strings.Cut(s[4:], "\n---\n")
		Expect(found).To(BeTrue())
		var fm map[string]interface{}
		Expect(yaml.Unmarshal([]byte(before), &fm)).To(Succeed())

		Expect(fm["status"]).To(Equal("completed"))
		Expect(fm["lock_cluster"]).To(Equal("six"))
		Expect(fm["lock_job"]).To(Equal("job-current"))
		Expect(fm["lock_id"]).To(Equal("lock-current"))
		Expect(fm["lock_valid_until"]).To(
			Equal(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
		)
		Expect(fm["lock_keys"]).To(ConsistOf("lock_cluster", "lock_id"))
	})
})
