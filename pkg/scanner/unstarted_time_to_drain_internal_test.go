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
// pair and queued_at anchor.
func unstartedQueueRecord(
	id, status, stage, assignee string,
	queuedAt time.Time,
) string {
	return openTaskCensusRecord(
		"task_identifier: "+id,
		"status: "+status,
		"stage: "+stage,
		"assignee: "+assignee,
		"queued_at: \""+queuedAt.UTC().Format(time.RFC3339)+"\"",
	)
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

	It("computes depth times 3600 over trailing completions (AC 9)", func() {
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
				unstartedRecordID(i), "completed", stage, assignee, queuedAt,
			)
		}
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, stage, assignee)).To(Equal(4.0))
		Expect(unstartedQueueTimeToDrain(vault, stage, assignee)).To(Equal(7200.0))
	})

	It("records no completion on the first pass (AC 10)", func() {
		const vault = "unstarted-first-pass"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"done.md": unstartedQueueRecord("id-done", "completed", "prod", "agent", queuedAt),
			"open.md": unstartedQueueRecord("id-open", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("counts an open-to-terminal transition once (AC 10)", func() {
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

		files["a.md"] = unstartedQueueRecord("id-a", "completed", "prod", "agent", queuedAt)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))
	})

	It("does not count a record terminal in both passes (AC 10)", func() {
		const vault = "unstarted-terminal-both"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"done.md": unstartedQueueRecord("id-done", "completed", "prod", "agent", queuedAt),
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

	It("does not count a record moving to hold as a completion (AC 10)", func() {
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

		files["a.md"] = unstartedQueueRecord("id-a", "hold", "prod", "agent", queuedAt)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("does not treat a hold in the previous pass as open (AC 10)", func() {
		const vault = "unstarted-hold-to-completed"
		queuedAt := time.Now().Add(-time.Hour)
		files := map[string]string{
			"held.md": unstartedQueueRecord("id-held", "hold", "prod", "agent", queuedAt),
			"open.md": unstartedQueueRecord("id-open", "in_progress", "prod", "agent", queuedAt),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))

		files["held.md"] = unstartedQueueRecord("id-held", "completed", "prod", "agent", queuedAt)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(math.Inf(1)))
	})

	It("counts a renamed record once by task_identifier (AC 10)", func() {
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
			renamedID, "completed", "prod", "agent", queuedAt,
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueTimeToDrain(vault, "prod", "agent")).To(Equal(3600.0))
	})

	It("prunes a completion older than the trailing window (AC 12)", func() {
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
		files["a.md"] = unstartedQueueRecord("id-a", "completed", "prod", "agent", queuedAt)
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
