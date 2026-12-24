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
	libtimemocks "github.com/bborbe/time/mocks"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
)

var _ = Describe("CreateTask Lock fields", func() {
	var (
		ctx       context.Context
		tmpDir    string
		taskDir   string
		fakeVault *mocks.VaultAPIClient
		executor  cdb.CommandObjectExecutorTx
		schemaID  cdb.SchemaID
		clock     *libtimemocks.CurrentDateTimeGetter
	)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "create-lock-test-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
		clock = &libtimemocks.CurrentDateTimeGetter{}
		clock.NowReturns(libtime.DateTime(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)))
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		executor = command.NewCreateTaskExecutor(
			fakeVault,
			taskDir,
			"openclaw",
			clock,
			testK,
			nil,
			nil,
		)
		schemaID = cdb.SchemaID{Group: "agent", Kind: "task", Version: "v1"}
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	buildCmdObj := func(cmd task.CreateCommand) cdb.CommandObject {
		event, err := base.ParseEvent(ctx, cmd)
		Expect(err).NotTo(HaveOccurred())
		return cdb.CommandObject{
			Command: base.Command{
				RequestID: base.NewRequestID(),
				Operation: task.CreateCommandOperation,
				Initiator: "test",
				Data:      event,
			},
			SchemaID: schemaID,
		}
	}

	It("strips Lock fields from a created task and logs each drop", func() {
		cmd := buildCmdObj(task.CreateCommand{
			TaskIdentifier: lib.TaskIdentifier("lock-create-uuid"),
			Title:          "lock-create",
			TargetVault:    "openclaw",
			Frontmatter: lib.TaskFrontmatter{
				"status":           "next",
				"assignee":         "claude",
				"lock_cluster":     "six",
				"lock_job":         "job-spoof",
				"lock_id":          "lock-spoof",
				"lock_valid_until": "2026-12-24T12:00:00Z",
				"lock_keys":        []any{"lock_id"},
			},
		})
		var err error
		captured := captureGlogInfo(func() {
			_, _, err = executor.HandleCommand(ctx, nil, cmd)
		})
		Expect(err).NotTo(HaveOccurred())

		raw, readErr := os.ReadFile(filepath.Join(tmpDir, taskDir, "lock-create.md"))
		Expect(readErr).NotTo(HaveOccurred())
		s := string(raw)
		Expect(s).To(HavePrefix("---\n"))
		before, _, found := strings.Cut(s[4:], "\n---\n")
		Expect(found).To(BeTrue())
		var fm map[string]interface{}
		Expect(yaml.Unmarshal([]byte(before), &fm)).To(Succeed())

		Expect(fm["status"]).To(Equal("next"))
		Expect(fm["assignee"]).To(Equal("claude"))
		for key := range fm {
			Expect(strings.HasPrefix(key, "lock_")).To(
				BeFalse(),
				"created file must not carry lock key %s",
				key,
			)
		}
		for _, field := range []string{
			"lock_cluster", "lock_job", "lock_id", "lock_valid_until", "lock_keys",
		} {
			Expect(captured).To(
				ContainSubstring("event=lock_field_dropped task=lock-create-uuid field=" + field),
			)
		}
	})
})
