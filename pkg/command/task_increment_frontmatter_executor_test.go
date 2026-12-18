// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"context"
	"errors"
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
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/command"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/routing"
	"github.com/bborbe/agent-task-controller/pkg/testvault"
)

var _ = Describe("NewIncrementFrontmatterExecutor", func() {
	var (
		ctx       context.Context
		tmpDir    string
		taskDir   string
		fakeGit   *testvault.Client
		fakeVault *mocks.VaultAPIClient
		executor  cdb.CommandObjectExecutorTx
		schemaID  cdb.SchemaID
	)

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "increment-fm-test-*")
		Expect(err).NotTo(HaveOccurred())

		taskDir = "tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())

		fakeGit = &testvault.Client{Dir: tmpDir}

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

	writeTaskFile := func(name, content string) string {
		absPath := filepath.Join(tmpDir, taskDir, name)
		Expect(os.WriteFile(absPath, []byte(content), 0600)).To(Succeed())
		return absPath
	}

	parseFrontmatter := func(absPath string) map[string]interface{} {
		content, err := os.ReadFile(absPath) // #nosec G304 -- test helper
		Expect(err).NotTo(HaveOccurred())
		s := string(content)
		Expect(s).To(HavePrefix("---\n"))
		rest := s[4:]
		before, _, found := strings.Cut(rest, "\n---\n")
		Expect(found).To(BeTrue())
		var fm map[string]interface{}
		Expect(yaml.Unmarshal([]byte(before), &fm)).To(Succeed())
		return fm
	}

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

	Describe("CommandOperation", func() {
		It("returns increment-frontmatter", func() {
			Expect(
				executor.CommandOperation(),
			).To(Equal(base.CommandOperation("increment-frontmatter")))
		})
	})

	Describe("HandleCommand", func() {
		Context("trigger_count idempotency per (job, task)", func() {
			It(
				"counts one increment when two commands carry the same JobName",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: job-dedupe-uuid\ntrigger_count: 1\nmax_triggers: 3\n---\nbody\n",
					)
					before := testutil.ToFloat64(
						metrics.FrontmatterCommandsTotal.WithLabelValues(
							"increment-frontmatter",
							"success",
						),
					)
					firstCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("job-dedupe-uuid"),
						Field:          "trigger_count",
						Delta:          1,
						JobName:        "job-abc",
					})
					_, _, err := executor.HandleCommand(ctx, nil, firstCmd)
					Expect(err).NotTo(HaveOccurred())

					duplicateCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("job-dedupe-uuid"),
						Field:          "trigger_count",
						Delta:          1,
						JobName:        "job-abc",
					})
					_, _, err = executor.HandleCommand(ctx, nil, duplicateCmd)
					Expect(errors.Is(err, cdb.ErrCommandObjectSkipped)).To(BeTrue())

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
					Expect(fm["trigger_count_job"]).To(Equal("job-abc"))
					content, readErr := os.ReadFile(taskFile) // #nosec G304 -- test helper
					Expect(readErr).NotTo(HaveOccurred())
					Expect(string(content)).NotTo(ContainSubstring("## Trigger Cap Escalation"))
					// the duplicate skipped the PATCH entirely
					Expect(fakeVault.PatchTaskCallCount()).To(Equal(1))
					Expect(
						testutil.ToFloat64(
							metrics.FrontmatterCommandsTotal.WithLabelValues(
								"increment-frontmatter",
								"success",
							),
						),
					).To(Equal(before + 1))
				},
			)

			It(
				"does not skip a different field sharing the JobName and writes no marker",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: retry-field-uuid\ntrigger_count: 1\ntrigger_count_job: job-abc\nretry_count: 0\n---\nbody\n",
					)
					cmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("retry-field-uuid"),
						Field:          "retry_count",
						Delta:          1,
						JobName:        "job-abc",
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd)
					Expect(err).NotTo(HaveOccurred())

					fm := parseFrontmatter(taskFile)
					Expect(fm["retry_count"]).To(BeNumerically("==", 1))
					Expect(fm["trigger_count"]).To(BeNumerically("==", 1))
					Expect(fm["trigger_count_job"]).To(Equal("job-abc"))
				},
			)

			It(
				"writes the marker and adds the full delta once, then skips a repeat Job",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: delta-two-uuid\ntrigger_count: 1\nmax_triggers: 10\n---\nbody\n",
					)
					firstCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("delta-two-uuid"),
						Field:          "trigger_count",
						Delta:          2,
						JobName:        "job-abc",
					})
					_, _, err := executor.HandleCommand(ctx, nil, firstCmd)
					Expect(err).NotTo(HaveOccurred())

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 3))
					Expect(fm["trigger_count_job"]).To(Equal("job-abc"))

					repeatCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("delta-two-uuid"),
						Field:          "trigger_count",
						Delta:          2,
						JobName:        "job-abc",
					})
					_, _, err = executor.HandleCommand(ctx, nil, repeatCmd)
					Expect(errors.Is(err, cdb.ErrCommandObjectSkipped)).To(BeTrue())

					fm = parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 3))
					Expect(fakeVault.PatchTaskCallCount()).To(Equal(1))
				},
			)

			It(
				"keeps the marker across a trigger-scope reset and still skips the same Job",
				func() {
					writeTaskFile(
						"task.md",
						"---\ntask_identifier: scope-reset-uuid\ntrigger_count: 0\ntrigger_scope: planning\nmax_triggers: 10\n---\nbody\n",
					)
					firstCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("scope-reset-uuid"),
						Field:          "trigger_count",
						Delta:          1,
						JobName:        "job-abc",
					})
					_, _, err := executor.HandleCommand(ctx, nil, firstCmd)
					Expect(err).NotTo(HaveOccurred())

					updateExecutor := command.NewUpdateFrontmatterExecutor(
						fakeVault,
						"openclaw",
						libtime.NewCurrentDateTime(),
						metrics.New(),
						nil,
						nil,
					)
					updateEvent, err := base.ParseEvent(ctx, task.UpdateFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("scope-reset-uuid"),
						Updates: lib.TaskFrontmatter{
							"trigger_scope": "execution:",
							"trigger_count": 1,
						},
					})
					Expect(err).NotTo(HaveOccurred())
					updateCmd := cdb.CommandObject{
						Command: base.Command{
							RequestID: base.NewRequestID(),
							Operation: command.UpdateFrontmatterCommandOperation,
							Initiator: "test",
							Data:      updateEvent,
						},
						SchemaID: schemaID,
					}
					_, _, err = updateExecutor.HandleCommand(ctx, nil, updateCmd)
					Expect(err).NotTo(HaveOccurred())

					repeatCmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("scope-reset-uuid"),
						Field:          "trigger_count",
						Delta:          1,
						JobName:        "job-abc",
					})
					_, _, err = executor.HandleCommand(ctx, nil, repeatCmd)
					Expect(errors.Is(err, cdb.ErrCommandObjectSkipped)).To(BeTrue())
				},
			)

			It(
				"replaces the marker and counts when a different Job arrives",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: job-replace-uuid\ntrigger_count: 1\ntrigger_count_job: job-abc\nmax_triggers: 10\n---\nbody\n",
					)
					cmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("job-replace-uuid"),
						Field:          "trigger_count",
						Delta:          1,
						JobName:        "job-def",
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd)
					Expect(err).NotTo(HaveOccurred())

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
					Expect(fm["trigger_count_job"]).To(Equal("job-def"))
				},
			)

			It(
				"counts a new Job and escalates at the cap",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: job-new-uuid\ntrigger_count: 1\nmax_triggers: 3\n---\nbody\n",
					)
					for _, jobName := range []string{"job-abc", "job-def"} {
						cmd := buildCmdObj(task.IncrementFrontmatterCommand{
							TaskIdentifier: lib.TaskIdentifier("job-new-uuid"),
							Field:          "trigger_count",
							Delta:          1,
							JobName:        jobName,
						})
						_, _, err := executor.HandleCommand(ctx, nil, cmd)
						Expect(err).NotTo(HaveOccurred())
					}

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 3))
					Expect(fm["trigger_count_job"]).To(Equal("job-def"))
					content, readErr := os.ReadFile(taskFile) // #nosec G304 -- test helper
					Expect(readErr).NotTo(HaveOccurred())
					Expect(string(content)).To(ContainSubstring("## Trigger Cap Escalation"))
				},
			)

			It(
				"counts every increment and writes no marker when JobName is empty",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: job-empty-uuid\ntrigger_count: 0\nmax_triggers: 3\n---\nbody\n",
					)
					for range 2 {
						cmd := buildCmdObj(task.IncrementFrontmatterCommand{
							TaskIdentifier: lib.TaskIdentifier("job-empty-uuid"),
							Field:          "trigger_count",
							Delta:          1,
						})
						_, _, err := executor.HandleCommand(ctx, nil, cmd)
						Expect(err).NotTo(HaveOccurred())
					}

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
					_, hasMarker := fm["trigger_count_job"]
					Expect(hasMarker).To(BeFalse())
				},
			)
		})

		Context("task-PATCH allowlist boundary contract", func() {
			It("admits trigger_count_job", func() {
				// The in-repo fake does not validate patch keys; this is the check
				// that fails fast if the pinned bborbe/agent release lacks the
				// allowlist entry vault-api enforces.
				Expect(lib.TaskPatchFieldAdmitted("trigger_count_job")).To(BeTrue())
			})
		})

		Context("monotonic increment across sequential commands", func() {
			It("produces value 2 after two increment-by-1 commands", func() {
				taskFile := writeTaskFile(
					"task.md",
					"---\ntask_identifier: inc-test-uuid\ntrigger_count: 0\n---\nbody\n",
				)
				cmd1 := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("inc-test-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd1)
				Expect(err).NotTo(HaveOccurred())

				// Simulate second command: stub now reads updated file
				cmd2 := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("inc-test-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err = executor.HandleCommand(ctx, nil, cmd2)
				Expect(err).NotTo(HaveOccurred())

				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
			})
		})

		Context("phase escalation at cap", func() {
			It(
				"clears assignee and preserves phase when trigger_count reaches max_triggers",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: cap-test-uuid\ntrigger_count: 0\nmax_triggers: 2\n---\nbody\n",
					)
					// First increment: 0 -> 1, no escalation
					cmd1 := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("cap-test-uuid"),
						Field:          "trigger_count",
						Delta:          1,
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd1)
					Expect(err).NotTo(HaveOccurred())
					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 1))
					Expect(fm["phase"]).To(BeNil())

					// Second increment: 1 -> 2, escalation fires
					cmd2 := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("cap-test-uuid"),
						Field:          "trigger_count",
						Delta:          1,
					})
					_, _, err = executor.HandleCommand(ctx, nil, cmd2)
					Expect(err).NotTo(HaveOccurred())
					fm = parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
					Expect(fm["phase"]).NotTo(Equal("human_review"))
					Expect(fm["assignee"]).To(BeEmpty())
				},
			)

			It("preserves phase: planning when trigger_count reaches max_triggers", func() {
				taskFile := writeTaskFile(
					"cap-planning.md",
					"---\ntask_identifier: cap-planning-uuid\ntrigger_count: 1\nmax_triggers: 2\nphase: planning\nassignee: some-agent\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("cap-planning-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
				Expect(fm["phase"]).To(Equal("planning"))
				Expect(fm["phase"]).NotTo(Equal("human_review"))
				Expect(fm["assignee"]).To(BeEmpty())
			})

			It("preserves phase: in_progress when trigger_count reaches max_triggers", func() {
				taskFile := writeTaskFile(
					"cap-in-progress.md",
					"---\ntask_identifier: cap-in-progress-uuid\ntrigger_count: 1\nmax_triggers: 2\nphase: in_progress\nassignee: some-agent\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("cap-in-progress-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
				Expect(fm["phase"]).To(Equal("in_progress"))
				Expect(fm["phase"]).NotTo(Equal("human_review"))
				Expect(fm["assignee"]).To(BeEmpty())
			})

			It("preserves phase: ai_review when trigger_count reaches max_triggers", func() {
				taskFile := writeTaskFile(
					"cap-ai-review.md",
					"---\ntask_identifier: cap-ai-review-uuid\ntrigger_count: 1\nmax_triggers: 2\nphase: ai_review\nassignee: some-agent\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("cap-ai-review-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
				Expect(fm["phase"]).To(Equal("ai_review"))
				Expect(fm["phase"]).NotTo(Equal("human_review"))
				Expect(fm["assignee"]).To(BeEmpty())
			})

			It("preserves assignee when max_triggers is absent (recurring task)", func() {
				taskFile := writeTaskFile(
					"cap-absent.md",
					"---\ntask_identifier: cap-absent-uuid\ntrigger_count: 3\nphase: planning\nassignee: sentry-collector-agent\n---\nbody\n",
				)
				// trigger_count 3 -> 4 would trip the lib default-3 cap; absent
				// max_triggers means no cap, so the routing assignee survives.
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("cap-absent-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 4))
				Expect(fm["phase"]).To(Equal("planning"))
				Expect(fm["assignee"]).To(Equal("sentry-collector-agent"))
			})

			It(
				"escalates a ref-bearing task with no max_triggers at the lib default cap",
				func() {
					// The exact production shape of the seven parked pr-review records:
					// a ref, no max_triggers, trigger_count 2 -> 3. Before the fix the
					// cap only engaged when max_triggers was present, so this increment
					// charged the budget silently and the task parked with a live
					// assignee and no job. It must now clear the assignee, capture it in
					// previous_assignee, and record the escalation section.
					taskFile := writeTaskFile(
						"cap-ref.md",
						"---\ntask_identifier: cap-ref-uuid\ntrigger_count: 2\nphase: planning\nassignee: pr-reviewer-agent\nref: 43b06f44\n---\n## Failure\n- **Reason:** deadline_exceeded\n",
					)
					cmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("cap-ref-uuid"),
						Field:          "trigger_count",
						Delta:          1,
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd)
					Expect(err).NotTo(HaveOccurred())

					fm := parseFrontmatter(taskFile)
					Expect(fm["trigger_count"]).To(BeNumerically("==", 3))
					Expect(fm["assignee"]).To(BeEmpty())
					Expect(fm["previous_assignee"]).To(Equal("pr-reviewer-agent"))
					Expect(fm["phase"]).To(Equal("planning"))

					content, readErr := os.ReadFile(taskFile) // #nosec G304 -- test helper
					Expect(readErr).NotTo(HaveOccurred())
					body := string(content)
					Expect(body).To(ContainSubstring("## Trigger Cap Escalation"))
					Expect(body).To(ContainSubstring("**Trigger count:** 3"))
					Expect(body).To(ContainSubstring("**Max triggers:** 3"))
					// The pre-existing ## Failure section must survive the body PUT.
					Expect(body).To(ContainSubstring("deadline_exceeded"))
				},
			)
		})

		Context("no escalation below cap", func() {
			It("does not set human_review when trigger_count < max_triggers", func() {
				taskFile := writeTaskFile(
					"task.md",
					"---\ntask_identifier: nocap-uuid\ntrigger_count: 1\nmax_triggers: 3\nphase: ai_review\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("nocap-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 2))
				Expect(fm["phase"]).To(Equal("ai_review"))
			})
		})

		Context("field not present", func() {
			It("treats missing field as 0 and sets value to delta", func() {
				taskFile := writeTaskFile(
					"task.md",
					"---\ntask_identifier: missing-field-uuid\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("missing-field-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(BeNumerically("==", 1))
			})
		})

		Context("task not found", func() {
			It("returns nil without writing when no matching file exists", func() {
				// No task file written
				_, _, err := executor.HandleCommand(
					ctx,
					nil,
					buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("nonexistent-uuid"),
						Field:          "trigger_count",
						Delta:          1,
					}),
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(fakeGit.PatchTaskWithBodyCallCount()).To(Equal(0))
			})
		})

		Context("vault routing", func() {
			It(
				"skips a mismatched-vault command with zero git writes and zero not_found increments",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: cross-vault-uuid\nstatus: in_progress\nphase: ai_review\n---\nbody\n",
					)
					before := testutil.ToFloat64(
						metrics.FrontmatterCommandsTotal.WithLabelValues(
							"increment-frontmatter",
							"not_found",
						),
					)
					cmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("cross-vault-uuid"),
						TargetVault:    "personal",
						Field:          "trigger_count",
						Delta:          1,
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd)
					Expect(errors.Is(err, cdb.ErrCommandObjectSkipped)).To(BeTrue())
					// guard fires before the task-file lookup and before any write
					Expect(fakeGit.ListTasksCallCount()).To(Equal(0))
					Expect(fakeGit.PatchTaskWithBodyCallCount()).To(Equal(0))
					Expect(
						testutil.ToFloat64(
							metrics.FrontmatterCommandsTotal.WithLabelValues(
								"increment-frontmatter",
								"not_found",
							),
						),
					).To(Equal(before))
					// file untouched
					fm := parseFrontmatter(taskFile)
					_, hasTrigger := fm["trigger_count"]
					Expect(hasTrigger).To(BeFalse())
					_, hasTarget := fm["target_vault"]
					Expect(hasTarget).To(BeFalse())
				},
			)

			It("processes an empty-vault command (legacy fall-through)", func() {
				taskFile := writeTaskFile(
					"task.md",
					"---\ntask_identifier: legacy-uuid\nstatus: in_progress\nphase: ai_review\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("legacy-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				// The write is now a typed PATCH addressed by identifier, so the
				// "wrote exactly once" assertion moves to that seam. The file
				// content check below is what proves the write landed.
				Expect(fakeVault.PatchTaskCallCount()).To(Equal(1))
				fm := parseFrontmatter(taskFile)
				Expect(fm["trigger_count"]).To(Equal(1))
			})

			It(
				"heals a file lacking target_vault, stamping the controller vault in the same write",
				func() {
					taskFile := writeTaskFile(
						"task.md",
						"---\ntask_identifier: heal-uuid\nstatus: in_progress\nphase: ai_review\n---\nbody\n",
					)
					cmd := buildCmdObj(task.IncrementFrontmatterCommand{
						TaskIdentifier: lib.TaskIdentifier("heal-uuid"),
						Field:          "trigger_count",
						Delta:          1,
					})
					_, _, err := executor.HandleCommand(ctx, nil, cmd)
					Expect(err).NotTo(HaveOccurred())
					fm := parseFrontmatter(taskFile)
					Expect(fm["target_vault"]).To(Equal("openclaw"))
					// the stamped file read back through ShouldProcessResult no longer
					// falls through to the non-owning controller
					req := lib.Task{
						TaskIdentifier: lib.TaskIdentifier("heal-uuid"),
						Frontmatter: lib.TaskFrontmatter{
							"target_vault": "openclaw",
						},
					}
					Expect(routing.ShouldProcessResult(req, "personal")).To(BeFalse())
					Expect(routing.ShouldProcessResult(req, "openclaw")).To(BeTrue())
				},
			)

			It("never overrides an existing target_vault", func() {
				taskFile := writeTaskFile(
					"task.md",
					"---\ntask_identifier: stamped-uuid\nstatus: in_progress\nphase: ai_review\ntarget_vault: personal\n---\nbody\n",
				)
				cmd := buildCmdObj(task.IncrementFrontmatterCommand{
					TaskIdentifier: lib.TaskIdentifier("stamped-uuid"),
					Field:          "trigger_count",
					Delta:          1,
				})
				_, _, err := executor.HandleCommand(ctx, nil, cmd)
				Expect(err).NotTo(HaveOccurred())
				fm := parseFrontmatter(taskFile)
				Expect(fm["target_vault"]).To(Equal("personal"))
				Expect(fm["trigger_count"]).To(Equal(1))
			})
		})
	})
})
