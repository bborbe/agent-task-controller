// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package result_test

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

	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/result"
	"github.com/bborbe/agent-task-controller/pkg/testvault"
)

var _ = Describe("MergeFrontmatter Lock fields", func() {
	It("declares exactly the five Lock fields", func() {
		Expect(result.LockFieldsForTest()).To(HaveLen(5))
	})

	It("recognises every declared Lock key and rejects a non-Lock key", func() {
		for _, key := range result.LockFieldsForTest() {
			Expect(result.IsLockField(key)).To(BeTrue(), key)
		}
		Expect(result.IsLockField("status")).To(BeFalse())
		Expect(result.IsLockField("lock_unknown")).To(BeFalse())
	})

	It(
		"keeps on-disk Lock fields verbatim over differing incoming values and reports each decision",
		func() {
			existing := lib.TaskFrontmatter{
				"status":           "in_progress",
				"lock_cluster":     "six",
				"lock_job":         "job-current",
				"lock_id":          "lock-current",
				"lock_valid_until": "2026-12-24T12:00:00Z",
				"lock_keys":        []any{"lock_cluster", "lock_id"},
			}
			incoming := lib.TaskFrontmatter{
				"status":           "in_progress",
				"lock_cluster":     "sun",
				"lock_job":         "job-stale",
				"lock_id":          "lock-stale",
				"lock_valid_until": "2026-12-24T11:00:00Z",
				"lock_keys":        []any{"lock_job"},
			}
			merged, decisions := result.MergeFrontmatter(existing, incoming)
			Expect(merged["lock_cluster"]).To(Equal("six"))
			Expect(merged["lock_job"]).To(Equal("job-current"))
			Expect(merged["lock_id"]).To(Equal("lock-current"))
			Expect(merged["lock_valid_until"]).To(Equal("2026-12-24T12:00:00Z"))
			Expect(merged["lock_keys"]).To(Equal([]any{"lock_cluster", "lock_id"}))
			Expect(decisions).To(HaveLen(5))
			for _, d := range decisions {
				Expect(result.IsLockField(d.Field)).To(BeTrue())
				Expect(d.Kept).NotTo(BeNil())
			}
		},
	)

	It(
		"removes incoming Lock fields absent on disk and reports each with Kept nil",
		func() {
			existing := lib.TaskFrontmatter{"status": "in_progress"}
			incoming := lib.TaskFrontmatter{
				"status":           "in_progress",
				"lock_cluster":     "six",
				"lock_job":         "job-stale",
				"lock_id":          "lock-stale",
				"lock_valid_until": "2026-12-24T12:00:00Z",
				"lock_keys":        []any{"lock_id"},
			}
			merged, decisions := result.MergeFrontmatter(existing, incoming)
			for _, key := range result.LockFieldsForTest() {
				Expect(merged).NotTo(HaveKey(key), key)
			}
			Expect(decisions).To(HaveLen(5))
			for _, d := range decisions {
				Expect(result.IsLockField(d.Field)).To(BeTrue())
				Expect(d.Kept).To(BeNil())
				Expect(d.Rejected).NotTo(BeNil())
			}
		},
	)

	It("preserves on-disk Lock fields when incoming carries none, with no decisions", func() {
		existing := lib.TaskFrontmatter{
			"status":           "in_progress",
			"lock_cluster":     "six",
			"lock_job":         "job-current",
			"lock_id":          "lock-current",
			"lock_valid_until": "2026-12-24T12:00:00Z",
			"lock_keys":        []any{"lock_cluster"},
		}
		incoming := lib.TaskFrontmatter{"status": "in_progress", "phase": "done"}
		merged, decisions := result.MergeFrontmatter(existing, incoming)
		Expect(decisions).To(BeEmpty())
		Expect(merged["lock_cluster"]).To(Equal("six"))
		Expect(merged["lock_job"]).To(Equal("job-current"))
		Expect(merged["lock_id"]).To(Equal("lock-current"))
		Expect(merged["lock_valid_until"]).To(Equal("2026-12-24T12:00:00Z"))
		Expect(merged["lock_keys"]).To(Equal([]any{"lock_cluster"}))
	})

	It("keeps the on-disk Lock list verbatim and never unions a differing incoming list", func() {
		existing := lib.TaskFrontmatter{
			"status":    "in_progress",
			"lock_keys": []any{"lock_cluster", "lock_id"},
		}
		incoming := lib.TaskFrontmatter{
			"status":    "in_progress",
			"lock_keys": []any{"lock_job", "lock_valid_until"},
		}
		merged, decisions := result.MergeFrontmatter(existing, incoming)
		Expect(merged["lock_keys"]).To(Equal([]any{"lock_cluster", "lock_id"}))
		Expect(decisions).To(HaveLen(1))
		Expect(decisions[0].Field).To(Equal("lock_keys"))
		Expect(decisions[0].Kept).To(Equal([]any{"lock_cluster", "lock_id"}))
		Expect(decisions[0].Rejected).To(Equal([]any{"lock_job", "lock_valid_until"}))
	})

	It("produces no decision when on-disk and incoming Lock values are equal", func() {
		existing := lib.TaskFrontmatter{
			"status":    "in_progress",
			"lock_id":   "lock-current",
			"lock_keys": []any{"lock_id"},
		}
		incoming := lib.TaskFrontmatter{
			"status":    "in_progress",
			"lock_id":   "lock-current",
			"lock_keys": []any{"lock_id"},
		}
		merged, decisions := result.MergeFrontmatter(existing, incoming)
		Expect(decisions).To(BeEmpty())
		Expect(merged["lock_id"]).To(Equal("lock-current"))
	})

	lockEntries := make([]any, 0, len(result.LockFieldsForTest())+1)
	lockEntries = append(lockEntries, func(field string) {
		Expect(result.IsLockField(field)).To(BeTrue())
		existing := lib.TaskFrontmatter{"status": "in_progress", field: "current"}
		incoming := lib.TaskFrontmatter{"status": "in_progress", field: "stale"}
		merged, decisions := result.MergeFrontmatter(existing, incoming)
		Expect(merged[field]).To(Equal("current"))
		Expect(decisions).To(HaveLen(1))
		Expect(decisions[0].Field).To(Equal(field))
		Expect(decisions[0].Kept).To(Equal("current"))
		Expect(decisions[0].Rejected).To(Equal("stale"))
	})
	for _, key := range result.LockFieldsForTest() {
		lockEntries = append(lockEntries, Entry(key, key))
	}
	DescribeTable(
		"pins each declared Lock field and reports the differing incoming value",
		lockEntries...,
	)

	Describe("WriteResult Lock fields", func() {
		var (
			ctx      context.Context
			tmpDir   string
			taskDir  string
			fakeGit  *testvault.Client
			fakeTime *libtimemocks.CurrentDateTimeGetter
			writer   result.ResultWriter
		)

		BeforeEach(func() {
			ctx = context.Background()
			var err error
			tmpDir, err = os.MkdirTemp("", "result-writer-lock-*")
			Expect(err).NotTo(HaveOccurred())
			taskDir = "tasks"
			Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
			fakeGit = &testvault.Client{Dir: tmpDir}
			fakeTime = &libtimemocks.CurrentDateTimeGetter{}
			fakeTime.NowReturns(
				libtime.DateTime(time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)),
			)
			writer = result.NewResultWriter(
				fakeGit,
				taskDir,
				"openclaw",
				fakeTime,
				metrics.New(),
				libtime.NewWaiterDuration(),
				nil,
				nil,
				nil,
			)
		})

		AfterEach(func() {
			Expect(os.RemoveAll(tmpDir)).To(Succeed())
		})

		It(
			"keeps the current Lock fields on disk and omits every Lock key from the PATCH",
			func() {
				Expect(os.WriteFile(
					filepath.Join(tmpDir, taskDir, "lock-task.md"),
					[]byte(
						"---\n"+
							"task_identifier: lock-task-uuid\n"+
							"status: in_progress\n"+
							"phase: execution\n"+
							"target_vault: openclaw\n"+
							"lock_cluster: six\n"+
							"lock_job: job-current\n"+
							"lock_id: lock-current\n"+
							"lock_valid_until: 2026-12-24T12:00:00Z\n"+
							"lock_keys:\n"+
							"  - lock_cluster\n"+
							"  - lock_id\n"+
							"---\n"+
							"old body\n",
					),
					0600,
				)).To(Succeed())

				Expect(writer.WriteResult(ctx, lib.Task{
					TaskIdentifier: lib.TaskIdentifier("lock-task-uuid"),
					Frontmatter: lib.TaskFrontmatter{
						"task_identifier":  "lock-task-uuid",
						"status":           "completed",
						"phase":            "done",
						"lock_cluster":     "sun",
						"lock_job":         "job-spawn",
						"lock_id":          "lock-spawn",
						"lock_valid_until": "2026-12-24T11:00:00Z",
						"lock_keys":        []any{"lock_job"},
					},
					Content: lib.TaskContent("## Result\ndone\n"),
				})).To(Succeed())

				raw, err := os.ReadFile(filepath.Join(tmpDir, taskDir, "lock-task.md"))
				Expect(err).NotTo(HaveOccurred())
				fmStr, err := result.ExtractFrontmatter(ctx, raw)
				Expect(err).NotTo(HaveOccurred())
				var fm map[string]any
				Expect(yaml.Unmarshal([]byte(fmStr), &fm)).To(Succeed())

				Expect(fm["lock_cluster"]).To(Equal("six"))
				Expect(fm["lock_job"]).To(Equal("job-current"))
				Expect(fm["lock_id"]).To(Equal("lock-current"))
				Expect(fm["lock_valid_until"]).To(
					Equal(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
				)
				Expect(fm["lock_keys"]).To(Equal([]any{"lock_cluster", "lock_id"}))
				Expect(fm["status"]).To(Equal("completed"))

				fields := fakeGit.LastPatchFields()
				Expect(fields).To(HaveKey("status"))
				Expect(fields).To(HaveKey("phase"))
				for key := range fields {
					Expect(strings.HasPrefix(key, "lock_")).To(
						BeFalse(),
						"PATCH must not carry lock key %s",
						key,
					)
				}
			},
		)
	})
})
