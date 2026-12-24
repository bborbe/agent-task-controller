// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	lib "github.com/bborbe/agent"
	task "github.com/bborbe/agent/command/task"
	"github.com/bborbe/cqrs/base"
	"github.com/bborbe/cqrs/cdb"
	cqrsmocks "github.com/bborbe/cqrs/mocks"
	"github.com/bborbe/log"
	libtime "github.com/bborbe/time"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

var _ = Describe("IncrementFrontmatter Lock fields", func() {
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
		tmpDir, err = os.MkdirTemp("", "increment-lock-test-*")
		Expect(err).NotTo(HaveOccurred())
		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
		fakeVault = newFSTaskClient(tmpDir, taskDir)
		executor = command.NewIncrementFrontmatterExecutor(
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

	buildCmdObj := func(cmd task.IncrementFrontmatterCommand) cdb.CommandObject {
		event, err := base.ParseEvent(ctx, cmd)
		Expect(err).NotTo(HaveOccurred())
		return cdb.CommandObject{
			Command: base.Command{
				RequestID: base.NewRequestID(),
				Operation: command.IncrementFrontmatterCommandOperation,
				Initiator: "test",
				Data:      event,
			},
			SchemaID: schemaID,
		}
	}

	It("refuses a Lock field before any read, logs the refusal, and writes nothing", func() {
		cmd := buildCmdObj(task.IncrementFrontmatterCommand{
			TaskIdentifier: lib.TaskIdentifier("lock-inc-uuid"),
			Field:          "lock_id",
			Delta:          1,
		})
		var err error
		captured := captureGlogInfo(func() {
			_, _, err = executor.HandleCommand(ctx, nil, cmd)
		})
		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, cdb.ErrCommandObjectSkipped)).To(BeFalse())
		Expect(
			err.Error(),
		).To(ContainSubstring(`increment-frontmatter refuses lock field "lock_id"`))
		Expect(fakeVault.ReadTaskCallCount()).To(Equal(0))
		Expect(fakeVault.PatchTaskCallCount()).To(Equal(0))
		Expect(fakeVault.PutBodyCallCount()).To(Equal(0))
		Expect(captured).To(
			ContainSubstring("event=lock_field_refused task=lock-inc-uuid field=lock_id"),
		)
	})

	It("publishes a Failure result for a refused Lock field", func() {
		resultSender := &cqrsmocks.CDBResultObjectSender{}
		wrapped := cdb.NewCommandObjectExecutorTxResultSender(
			executor,
			resultSender,
			log.DefaultSamplerFactory,
		)
		cmd := buildCmdObj(task.IncrementFrontmatterCommand{
			TaskIdentifier: lib.TaskIdentifier("lock-inc-result-uuid"),
			Field:          "lock_job",
			Delta:          1,
		})
		_, _, err := wrapped.HandleCommand(ctx, nil, cmd)
		Expect(err).NotTo(HaveOccurred())
		Expect(resultSender.SendCallCount()).To(Equal(1))
		_, resultObject := resultSender.SendArgsForCall(0)
		Expect(resultObject.Result.Success).To(BeFalse())
		Expect(resultObject.Result.Message).To(ContainSubstring("refuses lock field"))
		Expect(fakeVault.ReadTaskCallCount()).To(Equal(0))
		Expect(fakeVault.PatchTaskCallCount()).To(Equal(0))
	})
})
