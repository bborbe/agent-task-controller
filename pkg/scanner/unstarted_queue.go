// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"math"
	"strings"
	"time"
)

// unstartedCompletionWindow is the trailing window over which completions are
// counted for the time-to-drain gauge. It is a package constant, not
// configuration: no env var, flag or chart value sets or disables it.
const unstartedCompletionWindow = 3600 * time.Second

// unstartedCompletion is one observed completion: the pass clock that observed
// the record turn terminal and the (stage, assignee) pair it completed in.
type unstartedCompletion struct {
	at   time.Time
	pair unstartedPair
}

// pruneUnstartedCompletions keeps every completion whose recorded time lies
// within unstartedCompletionWindow before now. A future timestamp (a backwards
// clock jump) stays in the window until the clock catches up.
func pruneUnstartedCompletions(
	history []unstartedCompletion,
	now time.Time,
) []unstartedCompletion {
	kept := make([]unstartedCompletion, 0, len(history))
	for _, completion := range history {
		if now.Sub(completion.at) > unstartedCompletionWindow {
			continue
		}
		kept = append(kept, completion)
	}
	return kept
}

// unstartedTimeToDrain is depth × 3600 ÷ completions observed in the trailing
// window, or +Inf when no completion was observed in the window.
func unstartedTimeToDrain(depth int, completions int) float64 {
	if completions <= 0 {
		return math.Inf(1)
	}
	return float64(depth) * unstartedCompletionWindow.Seconds() / float64(completions)
}

// unstartedPair is the label pair (stage, assignee) one unstarted-queue sample
// counts. The field order matches the gauge label order after "vault", which is
// the argument order of WithLabelValues and DeleteLabelValues.
type unstartedPair struct {
	stage    string
	assignee string
}

// unstartedFromMap reports whether one parsed frontmatter record is unstarted,
// and returns its parsed queued_at anchor when that field parses.
//
// Unstarted is: open (status neither completed, aborted nor hold — the same open
// set the task-age and census instruments use), queued_at present and non-empty,
// and job_started_at absent, empty or whitespace-only.
func unstartedFromMap(
	fmMap map[string]interface{},
) (unstarted bool, queuedAt time.Time, hasQueuedAt bool) {
	status := stringField(fmMap, "status")
	if status == "completed" || status == "aborted" || status == "hold" {
		return false, time.Time{}, false
	}
	parsed, present, ok := queuedAtOf(fmMap)
	if !present || jobStarted(fmMap) {
		return false, time.Time{}, false
	}
	return true, parsed, ok
}

// queuedAtOf reads one record's queued_at field. present is false when the field
// is missing, null or the empty string. ok is true only when the value parsed as
// RFC3339 or a date-only YYYY-MM-DD (midnight UTC); an unquoted YAML timestamp
// arrives as a time.Time and is used directly. A present but unparseable value
// still counts the record toward depth and contributes nothing to the age.
func queuedAtOf(fmMap map[string]interface{}) (parsed time.Time, present bool, ok bool) {
	value, exists := fmMap["queued_at"]
	if !exists || value == nil {
		return time.Time{}, false, false
	}
	switch v := value.(type) {
	case string:
		if v == "" {
			return time.Time{}, false, false
		}
		parsed, ok := parseTaskAgeTimestamp(v)
		return parsed, true, ok
	case time.Time:
		return v, true, true
	default:
		return time.Time{}, true, false
	}
}

// jobStarted reports whether a record carries a started job. job_started_at
// absent, null, empty or whitespace-only means no job has started.
func jobStarted(fmMap map[string]interface{}) bool {
	value, exists := fmMap["job_started_at"]
	if !exists || value == nil {
		return false
	}
	if s, ok := value.(string); ok {
		return strings.TrimSpace(s) != ""
	}
	return true
}

// publishUnstartedQueueCounts writes the depth, oldest-age and time-to-drain
// gauges for every pair present in counts, then deletes the series of every pair
// the previous pass published and this pass did not see. Delete, never Reset:
// DeleteLabelValues is scoped to this controller's own vault value, so another
// controller's series are never touched.
func (v *vaultScanner) publishUnstartedQueueCounts(
	counts map[unstartedPair]int,
	oldest map[unstartedPair]time.Duration,
	completions []unstartedCompletion,
) {
	depth := v.metrics.UnstartedTasks()
	oldestAge := v.metrics.UnstartedOldestAgeSeconds()
	timeToDrain := v.metrics.UnstartedTimeToDrainSeconds()
	trailing := make(map[unstartedPair]int)
	for _, completion := range completions {
		trailing[completion.pair]++
	}
	for pair, count := range counts {
		depth.WithLabelValues(v.vaultName, pair.stage, pair.assignee).Set(float64(count))
		oldestAge.WithLabelValues(v.vaultName, pair.stage, pair.assignee).
			Set(float64(oldest[pair] / time.Second))
		timeToDrain.WithLabelValues(v.vaultName, pair.stage, pair.assignee).
			Set(unstartedTimeToDrain(count, trailing[pair]))
	}
	for pair := range v.unstartedPairs {
		if _, present := counts[pair]; present {
			continue
		}
		depth.DeleteLabelValues(v.vaultName, pair.stage, pair.assignee)
		oldestAge.DeleteLabelValues(v.vaultName, pair.stage, pair.assignee)
		timeToDrain.DeleteLabelValues(v.vaultName, pair.stage, pair.assignee)
	}
	v.unstartedPairs = make(map[unstartedPair]struct{}, len(counts))
	for pair := range counts {
		v.unstartedPairs[pair] = struct{}{}
	}
}
