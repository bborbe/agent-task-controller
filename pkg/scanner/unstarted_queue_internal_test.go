// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package scanner's unstarted-queue pass is unexported, so these specs live in the
// package itself rather than in scanner_test. They read the published gauges through
// prometheus.DefaultGatherer because the pass writes into the process-wide registry
// that metrics.New() returns.
package scanner

import (
	"context"
	"os"
	"sort"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"

	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

// unstartedQueueScanner builds a scanner over an in-memory file set. listFiles
// iterates the map live, so a spec can rewrite or delete a key between passes.
func unstartedQueueScanner(vaultName string, files map[string]string) *vaultScanner {
	return &vaultScanner{
		metrics:   metrics.New(),
		vaultName: vaultName,
		taskDir:   "tasks",
		ops: fileOps{
			listFiles: func(_ context.Context, _ string) ([]string, error) {
				paths := make([]string, 0, len(files))
				for relPath := range files {
					paths = append(paths, relPath)
				}
				sort.Strings(paths)
				return paths, nil
			},
			readFile: func(_ context.Context, relPath string) ([]byte, error) {
				content, ok := files[relPath]
				if !ok {
					return nil, os.ErrNotExist
				}
				return []byte(content), nil
			},
		},
	}
}

// unstartedQueueFamily reports whether a gathered family carries exactly the
// vault/stage/assignee label set, without naming the metric in source.
func unstartedQueueFamily(mf *dto.MetricFamily) bool {
	samples := mf.GetMetric()
	if len(samples) == 0 {
		return false
	}
	names := map[string]bool{}
	for _, lp := range samples[0].GetLabel() {
		names[lp.GetName()] = true
	}
	return len(names) == 3 && names["vault"] && names["stage"] && names["assignee"]
}

// unstartedQueueGathered returns every gathered sample from the unstarted-queue
// families keyed by familyName\x00vault\x00stage\x00assignee. It gathers rather
// than reading the accessors, because WithLabelValues CREATES a series and would
// make every absence assertion vacuous.
func unstartedQueueGathered() map[string]float64 {
	mfs, err := prometheus.DefaultGatherer.Gather()
	Expect(err).NotTo(HaveOccurred())
	result := make(map[string]float64)
	for _, mf := range mfs {
		if !unstartedQueueFamily(mf) {
			continue
		}
		for _, sample := range mf.GetMetric() {
			labels := make(map[string]string, len(sample.GetLabel()))
			for _, lp := range sample.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			key := mf.GetName() + "\x00" + labels["vault"] + "\x00" +
				labels["stage"] + "\x00" + labels["assignee"]
			result[key] = sample.GetGauge().GetValue()
		}
	}
	return result
}

// unstartedQueueAbsent reports whether no gathered unstarted-queue family has a
// sample for the given pair in the given vault.
func unstartedQueueAbsent(vault, stage, assignee string) bool {
	suffix := "\x00" + vault + "\x00" + stage + "\x00" + assignee
	for key := range unstartedQueueGathered() {
		if strings.HasSuffix(key, suffix) {
			return false
		}
	}
	return true
}

// unstartedQueueDepth and unstartedQueueOldest read one sample through the
// accessors. Call them only where the sample is expected to exist: WithLabelValues
// creates a series when absent.
func unstartedQueueDepth(vault, stage, assignee string) float64 {
	return testutil.ToFloat64(
		metrics.New().UnstartedTasks().WithLabelValues(vault, stage, assignee),
	)
}

func unstartedQueueOldest(vault, stage, assignee string) float64 {
	return testutil.ToFloat64(
		metrics.New().UnstartedOldestAgeSeconds().WithLabelValues(vault, stage, assignee),
	)
}

// unstartedQueueQueuedAt builds a quoted queued_at frontmatter line d before now.
func unstartedQueueQueuedAt(d time.Duration) string {
	return `queued_at: "` + time.Now().Add(-d).UTC().Format(time.RFC3339) + `"`
}

// Every spec below uses its own vault name. The gauges are package-level and every
// spec reads the same registry, so a unique vault value keeps an absence assertion
// from depending on spec order.
var _ = Describe("unstarted queue metrics", func() {
	ctx := context.Background()

	It("classifies unstarted records per clause (AC 4)", func() {
		const vault = "unstarted-classify"
		files := map[string]string{
			"counted-in-progress.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: c1",
				"assignee: a1",
				unstartedQueueQueuedAt(time.Hour),
			),
			"counted-no-status.md": openTaskCensusRecord(
				"stage: c2",
				"assignee: a2",
				unstartedQueueQueuedAt(time.Hour),
			),
			"counted-empty-start.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: c3",
				"assignee: a3",
				unstartedQueueQueuedAt(time.Hour),
				`job_started_at: ""`,
			),
			"counted-blank-start.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: c4",
				"assignee: a4",
				unstartedQueueQueuedAt(time.Hour),
				`job_started_at: " "`,
			),
			"excluded-started.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: x1",
				"assignee: x1",
				unstartedQueueQueuedAt(time.Hour),
				`job_started_at: "2026-12-29T00:00:00Z"`,
			),
			"excluded-no-queued-at.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: x2",
				"assignee: x2",
			),
			"excluded-completed.md": openTaskCensusRecord(
				"status: completed",
				"stage: x3",
				"assignee: x3",
				unstartedQueueQueuedAt(time.Hour),
			),
			"excluded-aborted.md": openTaskCensusRecord(
				"status: aborted",
				"stage: x4",
				"assignee: x4",
				unstartedQueueQueuedAt(time.Hour),
			),
			"excluded-hold.md": openTaskCensusRecord(
				"status: hold",
				"stage: x5",
				"assignee: x5",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "c1", "a1")).To(Equal(1.0))
		Expect(unstartedQueueDepth(vault, "c2", "a2")).To(Equal(1.0))
		Expect(unstartedQueueDepth(vault, "c3", "a3")).To(Equal(1.0))
		Expect(unstartedQueueDepth(vault, "c4", "a4")).To(Equal(1.0))

		Expect(unstartedQueueAbsent(vault, "x1", "x1")).To(BeTrue())
		Expect(unstartedQueueAbsent(vault, "x2", "x2")).To(BeTrue())
		Expect(unstartedQueueAbsent(vault, "x3", "x3")).To(BeTrue())
		Expect(unstartedQueueAbsent(vault, "x4", "x4")).To(BeTrue())
		Expect(unstartedQueueAbsent(vault, "x5", "x5")).To(BeTrue())
	})

	It("counts depth per (stage, assignee) pair (AC 5)", func() {
		const vault = "unstarted-depth"
		record := func(stage, assignee string) string {
			return openTaskCensusRecord(
				"status: in_progress",
				"stage: "+stage,
				"assignee: "+assignee,
				unstartedQueueQueuedAt(time.Hour),
			)
		}
		files := map[string]string{
			"a.md": record("prod", "github-update-go-agent"),
			"b.md": record("prod", "github-update-go-agent"),
			"c.md": record("dev", "sentry-analyzer-agent"),
			"d.md": record("prod", "sentry-analyzer-agent"),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "prod", "github-update-go-agent")).To(Equal(2.0))
		Expect(unstartedQueueDepth(vault, "dev", "sentry-analyzer-agent")).To(Equal(1.0))
		Expect(unstartedQueueDepth(vault, "prod", "sentry-analyzer-agent")).To(Equal(1.0))
	})

	It("publishes missing stage and assignee as empty label values (AC 6)", func() {
		const vault = "unstarted-labels"
		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "", "")).To(Equal(1.0))
	})

	It("publishes non-string stage and assignee as empty label values (AC 6)", func() {
		const vault = "unstarted-labels-nonstring"
		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: 42",
				"assignee: [a]",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "", "")).To(Equal(1.0))
	})

	It("reports the maximum age per pair, clamped and parsed (AC 7)", func() {
		const vault = "unstarted-age"
		files := map[string]string{
			"young.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: two-hours",
				"assignee: agent",
				unstartedQueueQueuedAt(2*time.Hour),
			),
			"future.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: future",
				"assignee: agent",
				unstartedQueueQueuedAt(-time.Hour),
			),
			"date-quoted.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: date-quoted",
				"assignee: agent",
				`queued_at: "2026-01-01"`,
			),
			"date-unquoted.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: date-unquoted",
				"assignee: agent",
				"queued_at: 2026-01-01",
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueOldest(vault, "two-hours", "agent")).
			To(BeNumerically("~", 7200.0, 2))
		Expect(unstartedQueueOldest(vault, "future", "agent")).To(Equal(0.0))

		expectedDateAge := time.Since(
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		).Seconds()
		Expect(unstartedQueueOldest(vault, "date-quoted", "agent")).
			To(BeNumerically("~", expectedDateAge, 2))
		Expect(unstartedQueueOldest(vault, "date-unquoted", "agent")).
			To(BeNumerically("~", expectedDateAge, 2))

		files["older.md"] = openTaskCensusRecord(
			"status: in_progress",
			"stage: two-hours",
			"assignee: agent",
			unstartedQueueQueuedAt(3*time.Hour),
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueOldest(vault, "two-hours", "agent")).
			To(BeNumerically("~", 10800.0, 2))
		Expect(unstartedQueueDepth(vault, "two-hours", "agent")).To(Equal(2.0))
	})

	It("counts an unparseable queued_at toward depth with zero age (AC 8)", func() {
		const vault = "unstarted-unparseable"
		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: prod",
				"assignee: agent",
				`queued_at: "not-a-timestamp"`,
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueOldest(vault, "prod", "agent")).To(Equal(0.0))
	})

	It("deletes a vanished pair scoped to this vault (AC 13)", func() {
		const vault = "unstarted-delete"
		metrics.New().UnstartedTasks().
			WithLabelValues("unstarted-other-vault", "prod", "agent").
			Set(7)
		metrics.New().UnstartedOldestAgeSeconds().
			WithLabelValues("unstarted-other-vault", "prod", "agent").
			Set(9)

		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: prod",
				"assignee: agent",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))

		files["a.md"] = openTaskCensusRecord(
			"status: completed",
			"stage: prod",
			"assignee: agent",
			unstartedQueueQueuedAt(time.Hour),
		)
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueAbsent(vault, "prod", "agent")).To(BeTrue())
		Expect(testutil.ToFloat64(
			metrics.New().UnstartedTasks().
				WithLabelValues("unstarted-other-vault", "prod", "agent"),
		)).To(Equal(7.0))
		Expect(testutil.ToFloat64(
			metrics.New().UnstartedOldestAgeSeconds().
				WithLabelValues("unstarted-other-vault", "prod", "agent"),
		)).To(Equal(9.0))
	})

	It("writes nothing when the listing fails (AC 14)", func() {
		const vault = "unstarted-listfail"
		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: prod",
				"assignee: agent",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())
		beforeDepth := unstartedQueueDepth(vault, "prod", "agent")
		beforeOldest := unstartedQueueOldest(vault, "prod", "agent")

		v.ops.listFiles = func(_ context.Context, _ string) ([]string, error) {
			return nil, os.ErrPermission
		}
		_, _, _, ok = v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeFalse())
		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(beforeDepth))
		Expect(unstartedQueueOldest(vault, "prod", "agent")).To(Equal(beforeOldest))
		Expect(v.unstartedPairs).To(HaveKey(unstartedPair{stage: "prod", assignee: "agent"}))
	})

	It("labels the series with the constructor's vault name verbatim (AC 15)", func() {
		const vault = "openclaw"
		files := map[string]string{
			"a.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: prod",
				"assignee: agent",
				unstartedQueueQueuedAt(time.Hour),
			),
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth("openclaw", "prod", "agent")).To(Equal(1.0))
		Expect(unstartedQueueAbsent("private-agent", "prod", "agent")).To(BeTrue())
	})

	It("skips broken files without blanking the instrument", func() {
		const vault = "unstarted-broken"
		files := map[string]string{
			"good.md": openTaskCensusRecord(
				"status: in_progress",
				"stage: prod",
				"assignee: agent",
				unstartedQueueQueuedAt(time.Hour),
			),
			"no-frontmatter.md": "# no frontmatter\n",
			"unclosed.md":       "---\nstatus: [unclosed\n---\n",
		}
		v := unstartedQueueScanner(vault, files)
		_, _, _, ok := v.recomputeVaultMetrics(ctx)
		Expect(ok).To(BeTrue())

		Expect(unstartedQueueDepth(vault, "prod", "agent")).To(Equal(1.0))
		count := 0
		for key := range unstartedQueueGathered() {
			if strings.Contains(key, "\x00"+vault+"\x00") {
				count++
			}
		}
		Expect(count).To(Equal(2))
	})
})
