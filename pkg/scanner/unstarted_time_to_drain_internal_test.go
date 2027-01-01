// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package scanner's metrics pass is unexported, so these specs live in the
// package itself rather than in scanner_test. They read the package gauges through
// the metrics accessors and drive consecutive passes with controlled clocks.
package scanner

import (
	"context"
	"fmt"
	"math"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

// unstartedQueueTimeToDrain reads one time-to-drain sample through the accessor.
// Call it only where the sample is expected to exist.
func unstartedQueueTimeToDrain(vault, stage, assignee string) float64 {
	return testutil.ToFloat64(
		metrics.New().UnstartedTimeToDrainSeconds().WithLabelValues(vault, stage, assignee),
	)
}

// unstartedQueueRecord builds one task record with an explicit identity, status,
// pair and queued_at anchor. Any extra frontmatter lines are appended verbatim.
func unstartedQueueRecord(
	id, status, stage, assignee string,
	queuedAt time.Time,
	extra ...string,
) string {
	lines := make([]string, 0, 5+len(extra))
	lines = append(lines,
		"task_identifier: "+id,
		"status: "+status,
		"stage: "+stage,
		"assignee: "+assignee,
		"queued_at: \""+queuedAt.UTC().Format(time.RFC3339)+"\"",
	)
	lines = append(lines, extra...)
	return openTaskCensusRecord(lines...)
}

// unstartedTickerRecord builds an unstarted record in the shape the scanner's
// typed client parses, for the RunCycle / Run single-writer specs.
func unstartedTickerRecord(id, stage, assignee string) string {
	return openTaskCensusRecord(
		"task_identifier: "+id,
		"status: in_progress",
		"stage: "+stage,
		"assignee: "+assignee,
		"queued_at: \""+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+"\"",
	)
}

// unstartedRecordID returns a distinct identifier for spec record i.
func unstartedRecordID(i int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
}

// Every spec below uses its own vault name. The gauges are package-level and every
// spec reads the same registry, so a unique vault value keeps an absence assertion
// from depending on spec order.
var _ = Describe("unstarted time to drain", func() {
	ctx := context.Background()

	It("computes depth times 3600 over trailing starts (AC 2)", func() {
		const vault = "unstarted-drain-arithmetic"
		const stage, assignee = "prod", "github-update-go-agent"
		queuedAt := time.Now().Add(-time.Hour)
		files := make(map[string]string, 6)
		for i := 0; i < 6; i++ {
			files[fmt.Sprintf("r%d.md", i)] = unstartedQueueRecord(
				unstartedRecordID(i), "in_progress", stage, assignee, queuedAt,
			)
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, stage, assignee)).To(Equal(6.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, assignee)).To(Equal(math.Inf(1)))

		for i := 0; i < 2; i++ {
			files[fmt.Sprintf("r%d.md", i)] = unstartedQueueRecord(
				unstartedRecordID(i), "in_progress", stage, assignee, queuedAt,
				`job_started_at: "2026-12-29T00:00:00Z"`,
			)
		}
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, stage, assignee)).To(Equal(4.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, assignee)).To(Equal(7200.0))
	})

	It("records no start on the first pass (AC 3, AC 4)", func() {
		const vault = "unstarted-first-pass"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"done.md": unstartedQueueRecord(
				"id-done", "in_progress", "prod", "agent", queuedAt,
				`job_started_at: "2026-12-29T00:00:00Z"`,
			),
			"open.md": unstartedQueueRecord("id-open", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("counts an unstarted-to-started transition once (AC 4)", func() {
		const vault = "unstarted-transition"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "in_progress", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))
	})

	It("does not count a record terminal in both passes (AC 4)", func() {
		const vault = "unstarted-terminal-both"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"done.md": unstartedQueueRecord(
				"id-done", "completed", "prod", "agent", queuedAt,
				`job_started_at: "2026-12-29T00:00:00Z"`,
			),
			"open.md": unstartedQueueRecord("id-open", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		for i := 0; i < 2; i++ {
			_, _, _, ok := v.recomputeVaultMetrics(ctx)
			Expect(ok).To(BeTrue())
			Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
			Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
		}
	})

	It("does not count a record unstarted in both passes (AC 4)", func() {
		const vault = "unstarted-both-unstarted"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		for i := 0; i < 2; i++ {
			_, _, _, ok := v.recomputeVaultMetrics(ctx)
			Expect(ok).To(BeTrue())
			Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
			Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
		}
	})

	It("does not count a record moving to hold as a start (AC 4)", func() {
		const vault = "unstarted-hold-move"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "hold", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("counts an unstarted-to-completed start with job_started_at once (AC 4)", func() {
		const vault = "unstarted-completed-start"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "completed", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))
	})

	It("counts a renamed record once by task_identifier (AC 4)", func() {
		const vault = "unstarted-rename"
		queuedAt := time.Now().Add(-time.Hour)
		const renamedID = "11111111-1111-4111-8111-111111111111"
		files := map[string]string{
			"tasks/old.md": unstartedQueueRecord(
				renamedID, "in_progress", "prod", "agent", queuedAt,
			),
			"tasks/keep.md": unstartedQueueRecord(
				"22222222-2222-4222-8222-222222222222", "in_progress", "prod", "agent", queuedAt,
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))

		delete(files, "tasks/old.md")
		files["tasks/new.md"] = unstartedQueueRecord(
			renamedID, "in_progress", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))
	})

	It("attributes a start to the previous-pass pair (AC 5)", func() {
		const vault = "unstarted-attribution"
		const stage = "prod"
		const oldAssignee, newAssignee = "github-update-go-agent", "bborbe"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", stage, oldAssignee, queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", stage, newAssignee, queuedAt),
			"c.md": unstartedQueueRecord("id-c", "in_progress", stage, oldAssignee, queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, stage, oldAssignee)).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, oldAssignee)).To(Equal(math.Inf(1)))
		Expect(unstartedQueueDepth(vault, stage, newAssignee)).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, newAssignee)).To(Equal(math.Inf(1)))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "in_progress", stage, newAssignee, queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, stage, oldAssignee)).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, oldAssignee)).To(Equal(3600.0))
		Expect(unstartedQueueDepth(vault, stage, newAssignee)).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, newAssignee)).To(Equal(math.Inf(1)))
	})

	It("prunes a start older than the trailing window (AC 6)", func() {
		const vault = "unstarted-window"
		start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		queuedAt := start.Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		now := start
		v.nowFunc = func() time.Time { return now }

		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))

		now = start.Add(time.Minute)
		files["a.md"] = unstartedQueueRecord(
			"id-a", "in_progress", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))

		now = now.Add(3601 * time.Second)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("records a start at the pass clock, not the field's value", func() {
		const vault = "unstarted-pass-clock"
		start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		queuedAt := start.Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		now := start
		v.nowFunc = func() time.Time { return now }

		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "in_progress", "prod", "agent", queuedAt,
			`job_started_at: "2099-01-01T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))

		now = now.Add(3601 * time.Second)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("records no start and leaves previous state untouched on a failed listing", func() {
		const vault = "unstarted-listfail"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"a.md": unstartedQueueRecord("id-a", "in_progress", "prod", "agent", queuedAt),
			"b.md": unstartedQueueRecord("id-b", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(2.0))

		files["a.md"] = unstartedQueueRecord(
			"id-a", "in_progress", "prod", "agent", queuedAt,
			`job_started_at: "2026-12-29T00:00:00Z"`,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))

		beforeDepth := unstartedQueueDepth(vault, "prod", "agent")
		beforeTimeToDrain := unstartedQueueTimeToDrain(vault, "prod", "agent")
		beforePrevious := make(map[string]unstartedPair, len(v.unstartedPrevious))
		for identity, pair := range v.unstartedPrevious {
			beforePrevious[identity] = pair
		}
		beforeStarts := len(v.unstartedStarts)

		v.ops.listFiles = func(_ context.Context, _ string) ([]string, error) {
			return nil, os.ErrPermission
		}
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeFalse())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(beforeDepth))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).
			To(Equal(beforeTimeToDrain))
		Expect(v.unstartedPrevious).To(Equal(beforePrevious))
		Expect(len(v.unstartedStarts)).To(Equal(beforeStarts))
	})

	It("never writes the three series from RunCycle (AC 16)", func() {
		const vault = "unstarted-runcycle"
		const sentinel = 424242.0
		metrics.New().UnstartedTasks().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)
		metrics.New().UnstartedOldestAgeSeconds().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)
		metrics.New().UnstartedTimeToDrainSeconds().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)

		git := newTaskAgeTickerGitClient()
		git.setFile(
			"tasks/open.md",
			unstartedTickerRecord(
				"11111111-1111-4111-8111-111111111111", "prod", "agent",
			),
		)
		vs := NewVaultScanner(
			git, "tasks", 0, make(chan struct{}), metrics.New(), true, vault, 0,
		)

		vs.RunCycle(ctx, make(chan ScanResult, 1))

		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(sentinel))
		Expect(unstartedQueueOldest(vault, "prod", "agent")).To(Equal(sentinel))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(sentinel))
	})

	It("never writes the three series from Run with non-positive intervals (AC 16)", func() {
		const vault = "unstarted-run-zero"
		const sentinel = 424242.0
		metrics.New().UnstartedTasks().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)
		metrics.New().UnstartedOldestAgeSeconds().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)
		metrics.New().UnstartedTimeToDrainSeconds().
			WithLabelValues(vault, "prod", "agent").Set(sentinel)

		git := newTaskAgeTickerGitClient()
		git.setFile(
			"tasks/open.md",
			unstartedTickerRecord(
				"11111111-1111-4111-8111-111111111111", "prod", "agent",
			),
		)
		vs := NewVaultScanner(
			git, "tasks", 0, make(chan struct{}), metrics.New(), true, vault, 0,
		)

		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- vs.Run(runCtx, make(chan ScanResult, 1))
		}()

		Eventually(func() string {
			path, _, _ := vs.Resolve(ctx, "11111111-1111-4111-8111-111111111111")
			return path
		}, "2s").Should(Equal("tasks/open.md"))

		cancel()
		Eventually(done, "2s").Should(Receive(BeNil()))
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(sentinel))
		Expect(unstartedQueueOldest(vault, "prod", "agent")).To(Equal(sentinel))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(sentinel))
	})
})
