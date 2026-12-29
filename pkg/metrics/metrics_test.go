// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package metrics_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/bborbe/agent-task-controller/pkg/metrics"
)

var _ = Describe("Metrics", func() {
	It("registers all expected metric names in the default registry", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		names := make(map[string]bool, len(mfs))
		for _, mf := range mfs {
			names[mf.GetName()] = true
		}

		Expect(names).To(HaveKey("agent_controller_scan_cycles_total"))
		Expect(names).To(HaveKey("agent_controller_tasks_published_total"))
		Expect(names).To(HaveKey("agent_controller_results_written_total"))
		Expect(names).To(HaveKey("agent_controller_git_push_total"))
		Expect(names).To(HaveKey("agent_controller_conflict_resolutions_total"))
		Expect(names).To(HaveKey("agent_controller_frontmatter_commands_total"))
		Expect(names).To(HaveKey("agent_controller_git_rest_calls_total"))
		Expect(names).To(HaveKey("agent_controller_vault_scanner_skipped_files_total"))
		Expect(names).To(HaveKey("agent_controller_update_go_stuck_planning_tasks"))
		Expect(names).To(HaveKey("agent_controller_healthcheck_parked_probes"))
	})

	It("publishes the stuck-planning gauge at 0 before the first scan", func() {
		// A gauge with no value yet reads as "no data" to an alert query, which is
		// indistinguishable from "nothing is stuck". init() sets it explicitly so a
		// freshly started pod answers 0 rather than absent.
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		var found bool
		for _, mf := range mfs {
			if mf.GetName() != "agent_controller_update_go_stuck_planning_tasks" {
				continue
			}
			found = true
			Expect(mf.GetMetric()).To(HaveLen(1))
			Expect(mf.GetMetric()[0].GetGauge().GetValue()).To(BeNumerically("==", 0))
		}
		Expect(found).To(BeTrue())
	})

	It("publishes the parked-probe gauge at 0 before the first scan", func() {
		// Same reason as the stuck-planning gauge above: an unpublished series reads as
		// "no data", which is indistinguishable from "no probe is parked".
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		var found bool
		for _, mf := range mfs {
			if mf.GetName() != "agent_controller_healthcheck_parked_probes" {
				continue
			}
			found = true
			Expect(mf.GetMetric()).To(HaveLen(1))
			Expect(mf.GetMetric()[0].GetGauge().GetValue()).To(BeNumerically("==", 0))
		}
		Expect(found).To(BeTrue())
	})

	It("pre-initializes all scan_cycles_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_scan_cycles_total", "result")
		Expect(labels).To(ContainElements("changes", "no_changes", "error"))
	})

	It("pre-initializes all tasks_published_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_tasks_published_total", "type")
		Expect(labels).To(ContainElements("changed", "deleted"))
	})

	It("pre-initializes all results_written_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_results_written_total", "result")
		Expect(labels).To(ContainElements("success", "not_found", "unowned", "error"))
	})

	It("pre-initializes all git_push_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_git_push_total", "result")
		Expect(labels).To(ContainElements("success", "retry_success", "conflict_resolved", "error"))
	})

	It("pre-initializes all conflict_resolutions_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_conflict_resolutions_total", "result")
		Expect(labels).To(ContainElements("success", "error"))
	})

	It("pre-initializes all frontmatter_commands_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_frontmatter_commands_total", "operation")
		Expect(labels).To(ContainElements("increment-frontmatter", "update-frontmatter"))

		labels = gatherLabels(mfs, "agent_controller_frontmatter_commands_total", "outcome")
		Expect(labels).To(ContainElements("success", "error", "not_found"))
	})

	It("pre-initializes all git_rest_calls_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_git_rest_calls_total", "op")
		Expect(labels).To(ContainElements("get", "post", "delete", "list", "readiness"))

		labels = gatherLabels(mfs, "agent_controller_git_rest_calls_total", "status")
		Expect(labels).To(ContainElements("success", "error"))
	})

	It("pre-initializes all vault_scanner_skipped_files_total label combinations", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		labels := gatherLabels(mfs, "agent_controller_vault_scanner_skipped_files_total", "reason")
		Expect(labels).To(ContainElements(
			"invalid_frontmatter",
			"duplicate_frontmatter_invalid",
			"empty_status",
			"inject_task_identifier_failed",
			"read_failed",
			"auto_inject_disabled",
			"repair_not_converging",
		))
	})

	It("pre-initializes repair_not_converging at zero before any skip (spec 009 AC1)", func() {
		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		value, found := gatherCounterValue(
			mfs,
			"agent_controller_vault_scanner_skipped_files_total",
			"reason",
			"repair_not_converging",
		)
		Expect(found).To(BeTrue(), "repair_not_converging series must exist after init()")
		Expect(value).To(BeNumerically("==", 0))
	})
})

var _ = Describe("task age metrics (spec 019)", func() {
	It("publishes both families as gauges with exactly the frozen label names", func() {
		m := metrics.New()
		m.TaskOldestAgeSeconds("spec-019-labels").Set(1)
		for _, bucket := range metrics.AvailableTaskAgeBuckets {
			m.TaskAgeBucketTasks("spec-019-labels", bucket).Set(0)
		}

		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		ageFamily := findMetricFamily(mfs, "agent_controller_task_oldest_age_seconds")
		Expect(ageFamily).NotTo(BeNil(), "oldest-age family must be registered")
		Expect(ageFamily.GetType()).To(Equal(dto.MetricType_GAUGE))
		Expect(metricFamilyLabelNames(ageFamily)).To(Equal([]string{"vault"}))

		bucketFamily := findMetricFamily(mfs, "agent_controller_task_age_bucket_tasks")
		Expect(bucketFamily).NotTo(BeNil(), "bucket family must be registered")
		Expect(bucketFamily.GetType()).To(Equal(dto.MetricType_GAUGE))
		// The DTO reports label names sorted, so assert the exact set rather than
		// the declaration order.
		Expect(metricFamilyLabelNames(bucketFamily)).To(ConsistOf("vault", "bucket"))
	})

	It("exposes exactly the frozen bucket values as the closed set", func() {
		Expect(metrics.AvailableTaskAgeBuckets).To(HaveLen(4))

		values := make([]string, 0, len(metrics.AvailableTaskAgeBuckets))
		for _, bucket := range metrics.AvailableTaskAgeBuckets {
			values = append(values, bucket.String())
		}

		Expect(values).To(Equal([]string{"lt_1d", "1d_7d", "gt_7d", "undated"}))
	})
})

var _ = Describe("open task census metrics (spec 020)", func() {
	It("registers the family as a gauge with exactly the frozen label names", func() {
		metrics.New().OpenTasks().
			WithLabelValues("spec-020-labels", "planning", "github-update-go").
			Set(1)

		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		family := findMetricFamily(mfs, "agent_controller_open_tasks")
		Expect(family).NotTo(BeNil(), "open-tasks family must be registered")
		Expect(family.GetType()).To(Equal(dto.MetricType_GAUGE))
		// The DTO reports label names sorted, so assert the exact set rather than
		// the declaration order.
		Expect(metricFamilyLabelNames(family)).To(ConsistOf("vault", "phase", "task_type"))
	})

	It("reads back the value the default implementation wrote", func() {
		metrics.New().OpenTasks().
			WithLabelValues("spec-020-labels", "planning", "github-update-go").
			Set(1)

		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		family := findMetricFamily(mfs, "agent_controller_open_tasks")
		Expect(family).NotTo(BeNil(), "open-tasks family must be registered")

		value, found := gatherOpenTasksValue(
			family,
			"spec-020-labels",
			"planning",
			"github-update-go",
		)
		Expect(found).To(BeTrue(), "the spec-020-labels sample must exist")
		Expect(value).To(BeNumerically("==", 1))
	})

	It("returns the registered collector itself", func() {
		Expect(metrics.New().OpenTasks()).To(BeIdenticalTo(metrics.OpenTasks))
	})
})

var _ = Describe("unstarted queue metrics (spec 025)", func() {
	// gatherUnstartedValue returns the gauge value of the unstarted-queue sample
	// whose vault, stage and assignee labels all match, and whether it exists.
	gatherUnstartedValue := func(
		mf *dto.MetricFamily,
		vault string,
		stage string,
		assignee string,
	) (float64, bool) {
		for _, m := range mf.GetMetric() {
			labels := make(map[string]string, len(m.GetLabel()))
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["vault"] == vault && labels["stage"] == stage &&
				labels["assignee"] == assignee {
				return m.GetGauge().GetValue(), true
			}
		}
		return 0, false
	}

	It("registers each family as a gauge with exactly the frozen label names", func() {
		metrics.New().UnstartedTasks().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(1)
		metrics.New().UnstartedOldestAgeSeconds().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(2)
		metrics.New().UnstartedTimeToDrainSeconds().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(3)

		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		for _, name := range []string{
			"agent_controller_unstarted_tasks",
			"agent_controller_unstarted_oldest_age_seconds",
			"agent_controller_unstarted_time_to_drain_seconds",
		} {
			family := findMetricFamily(mfs, name)
			Expect(family).NotTo(BeNil(), name+" family must be registered")
			Expect(family.GetType()).To(Equal(dto.MetricType_GAUGE))
			// The DTO reports label names sorted, so assert the exact set rather than
			// the declaration order.
			Expect(metricFamilyLabelNames(family)).To(ConsistOf("vault", "stage", "assignee"))
		}
	})

	It("reads back the values the default implementation wrote", func() {
		metrics.New().UnstartedTasks().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(1)
		metrics.New().UnstartedOldestAgeSeconds().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(2)
		metrics.New().UnstartedTimeToDrainSeconds().
			WithLabelValues("spec-025-labels", "dev", "github-update-go-agent").
			Set(3)

		mfs, err := prometheus.DefaultGatherer.Gather()
		Expect(err).NotTo(HaveOccurred())

		for _, tc := range []struct {
			name  string
			value float64
		}{
			{"agent_controller_unstarted_tasks", 1},
			{"agent_controller_unstarted_oldest_age_seconds", 2},
			{"agent_controller_unstarted_time_to_drain_seconds", 3},
		} {
			family := findMetricFamily(mfs, tc.name)
			Expect(family).NotTo(BeNil(), tc.name+" family must be registered")

			value, found := gatherUnstartedValue(
				family,
				"spec-025-labels",
				"dev",
				"github-update-go-agent",
			)
			Expect(found).To(BeTrue(), "the spec-025-labels sample must exist")
			Expect(value).To(BeNumerically("==", tc.value))
		}
	})

	It("returns the registered collector itself", func() {
		Expect(metrics.New().UnstartedTasks()).To(BeIdenticalTo(metrics.UnstartedTasks))
		Expect(metrics.New().UnstartedOldestAgeSeconds()).
			To(BeIdenticalTo(metrics.UnstartedOldestAgeSeconds))
		Expect(metrics.New().UnstartedTimeToDrainSeconds()).
			To(BeIdenticalTo(metrics.UnstartedTimeToDrainSeconds))
	})
})

// findMetricFamily returns the family with the given name, or nil when absent.
func findMetricFamily(mfs []*dto.MetricFamily, name string) *dto.MetricFamily {
	for _, mf := range mfs {
		if mf.GetName() == name {
			return mf
		}
	}
	return nil
}

// metricFamilyLabelNames returns the label names of the family's first sample.
func metricFamilyLabelNames(mf *dto.MetricFamily) []string {
	samples := mf.GetMetric()
	if len(samples) == 0 {
		return nil
	}
	names := make([]string, 0, len(samples[0].GetLabel()))
	for _, lp := range samples[0].GetLabel() {
		names = append(names, lp.GetName())
	}
	return names
}

func gatherLabels(mfs []*dto.MetricFamily, metricName string, labelName string) []string {
	for _, mf := range mfs {
		if mf.GetName() != metricName {
			continue
		}
		var values []string
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == labelName {
					values = append(values, lp.GetValue())
				}
			}
		}
		return values
	}
	return nil
}

// gatherCounterValue returns the counter value of the sample of metricName whose
// label labelName equals labelValue, and whether such a sample exists at all.
func gatherCounterValue(
	mfs []*dto.MetricFamily,
	metricName string,
	labelName string,
	labelValue string,
) (float64, bool) {
	for _, mf := range mfs {
		if mf.GetName() != metricName {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == labelName && lp.GetValue() == labelValue {
					return m.GetCounter().GetValue(), true
				}
			}
		}
	}
	return 0, false
}

// gatherOpenTasksValue returns the gauge value of the open-tasks sample whose
// vault, phase and task_type labels all match, and whether such a sample exists.
func gatherOpenTasksValue(
	mf *dto.MetricFamily,
	vault string,
	phase string,
	taskType string,
) (float64, bool) {
	for _, m := range mf.GetMetric() {
		labels := make(map[string]string, len(m.GetLabel()))
		for _, lp := range m.GetLabel() {
			labels[lp.GetName()] = lp.GetValue()
		}
		if labels["vault"] == vault && labels["phase"] == phase &&
			labels["task_type"] == taskType {
			return m.GetGauge().GetValue(), true
		}
	}
	return 0, false
}
