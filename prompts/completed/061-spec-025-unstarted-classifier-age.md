---
status: completed
spec: [025-unstarted-queue-metrics]
summary: Extended the single metrics pass to classify unstarted records and publish per-(stage, assignee) depth and oldest-age gauges with vault-scoped deletion and focused internal specs.
execution_id: 04bd733b-cf19-5634-bd5d-88547f460074-exec-061-spec-025-unstarted-classifier-age
dark-factory-version: dev
created: "2026-12-29T02:05:00Z"
queued: "2026-12-29T01:47:20Z"
started: "2026-12-29T01:47:21Z"
completed: "2026-12-29T01:55:25Z"
branch: dark-factory/unstarted-queue-metrics
task: 04bd733b-cf19-5634-bd5d-88547f460074
---

# Classify unstarted records and publish queue depth and oldest age

<summary>

- The existing metrics pass now counts, per `(stage, assignee)` pair, how many task records are waiting unstarted.
- A record is unstarted when it is open (not completed, aborted or on hold), has a non-empty `queued_at` and has no job started.
- The `stage` and `assignee` label values come from the record's own frontmatter, passed through verbatim; a missing or non-string value becomes the empty label value and the record is still counted.
- The oldest age per pair is the maximum age of its unstarted records measured from `queued_at`, truncated to whole seconds and clamped to zero for future timestamps.
- A present but unparseable `queued_at` still counts toward depth and contributes nothing to the age, so a pair with only unparseable timestamps publishes an age of zero.
- A pair that no longer has an unstarted record is removed from the exposition, scoped to this controller's own vault so another vault's series is untouched.
- A failed listing writes nothing and leaves the previous values in place.
- The series are written only from the existing single metrics pass — no new ticker, no new listing and no new read of any task file.
- Focused internal specs cover the classification, per-pair depth, labels, age, deletion and failed-listing rules.

</summary>

<objective>

Extend the existing single metrics pass so it classifies unstarted task records, publishes the per-`(stage, assignee)` depth and oldest-age gauges through the accessors added by prompt 1, and deletes the pairs that vanished — scoped to this controller's vault value — with a focused internal spec for each Acceptance Criterion from 4 to 8, 13, 14 and 15 (spec 025, Desired Behavior 2, 3, 4 and 6).

</objective>

<context>

This repo has no root `CLAUDE.md`; the global YOLO container `CLAUDE.md` (already in your context) governs project conventions.

Read the spec: `specs/in-progress/025-unstarted-queue-metrics.md` — Desired Behavior 2, 3, 4 and 6, Acceptance Criteria 4-8, 13, 14 and 15, Constraints ("Frozen label names and sources", "Frozen unstarted definition", "Single writer", "No vault writes from the recompute"), Failure Modes rows 2, 3, 4 and 6, and the "Suggested Decomposition" table (this prompt is row 2).

DEPENDENCY — prompt 1 must have shipped before this prompt runs, because the pass writes through the accessors it added. Verify first:

```bash
grep -n 'UnstartedTasks() \*prometheus.GaugeVec' pkg/metrics/metrics.go
grep -n 'UnstartedOldestAgeSeconds() \*prometheus.GaugeVec' pkg/metrics/metrics.go
```

Expect both lines. If either returns nothing, STOP and report `status: failed` with message `"unstarted-queue metrics accessors not yet deployed (prompt 1)"` — do not write a pass that cannot publish.

Read these files before writing anything:

- `pkg/scanner/metrics_pass.go` — the existing single pass. Note exactly how it is built:
  - `recomputeVaultMetrics(ctx)` reads `now := time.Now()` once, lists `v.taskDir + "/*.md"` through `v.ops.listFiles`, returns immediately on a listing error, builds `previous := v.metricsFacts` and `next := make(map[string]fileFacts, len(paths))`, and loops with a non-blocking `select { case <-ctx.Done(): return ...; default: }` at the top of every iteration;
  - `metricsTally` accumulates one pass's instrument contributions; `newMetricsTally(censusCapacity int)` allocates its maps and `add(relPath, facts, now)` folds one file's facts in;
  - after the loop it assigns `v.metricsFacts = next` and calls `publishTaskAgeCounts`, `publishCensusCounts`, then sets the parked-probe and stuck-planning gauges.
- `pkg/scanner/metrics_facts.go` — `type fileFacts`, `factsOf(fmMap map[string]interface{}, content []byte, updatedAt *time.Time) fileFacts` (pure, no I/O, no clock read), and `factsFor` (the cache that re-reads only when the listing stamp moved).
- `pkg/scanner/open_task_census.go` — the sibling pair type `openTaskPair`, the `publishCensusCounts` publish/delete lifecycle (`DeleteLabelValues`, never `Reset`, scoped to `v.vaultName`), and `openTaskPairFromMap` (status neither `completed`, `aborted` nor `hold`).
- `pkg/scanner/task_age.go` — `parseTaskAgeTimestamp(value string) (time.Time, bool)` (RFC3339 or date-only `YYYY-MM-DD` as midnight UTC), `taskAgeTimestampOf` (handles an unquoted YAML timestamp arriving as `time.Time`), and the age truncate/clamp pattern.
- `pkg/scanner/stuck_planning.go` — `func stringField(fmMap map[string]interface{}, key string) string`, which returns `""` for a missing or non-string value. Use it for `status`, `stage`, `assignee` and `task_identifier`; do not write a second field reader.
- `pkg/scanner/vault_scanner.go` — the `vaultScanner` struct (fields `taskDir`, `metrics`, `ops`, `vaultName`, `openTaskPairs`, `metricsFacts`) and `fileOps` (`listFiles`, `readFile`, `writeFile`). The unstarted pass reads only `taskDir`, `ops`, `metrics` and `vaultName`; `recomputeVaultMetrics` is called by `sweepCappedIdle` and the specs.
- `pkg/scanner/open_task_census_internal_test.go` — the helper `openTaskCensusRecord(lines ...string) string` (builds a task file from raw frontmatter lines) and the `prometheus.DefaultGatherer` gather pattern.
- `pkg/scanner/metrics_pass_internal_test.go` — the collector snapshot pattern (`metricsPassSnapshot`) and the internal-spec style.
- `pkg/scanner/scanner_suite_test.go` — the suite entry point. Internal spec files declare `package scanner`; keep `package scanner`.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md` — Ginkgo/Gomega suite files, coverage expectations, error-path testing.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-context-cancellation-in-loops.md` — the non-blocking `select` check at the top of every loop iteration (the loop already has it; do not remove it).
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-prometheus-metrics-guide.md` — gauge vectors, `DeleteLabelValues`, label cardinality.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md` — `funlen` 80 lines / 50 statements, `nestif` 4, `gocognit` 20, `golines --max-len=100`, license headers.

Environment facts that shape this prompt:

- Do NOT run `kubectl*`, `docker`, `make build`, `make buca`, `gh`, or any deploy command.
- Do NOT commit. dark-factory owns git.
- The container's `.git` may be masked; do not rely on any `git` command for verification — use the filesystem greps and Go commands below instead.

</context>

<requirements>

All production code is in a new file `pkg/scanner/unstarted_queue.go`, plus struct-field additions in `pkg/scanner/vault_scanner.go`, `pkg/scanner/metrics_facts.go` and `pkg/scanner/metrics_pass.go`. All specs are in a new file `pkg/scanner/unstarted_queue_internal_test.go` with `package scanner`.

1. **Add the previous-pair set to the scanner struct.** In `pkg/scanner/vault_scanner.go`, add one field to `type vaultScanner struct`, immediately after the existing `openTaskPairs` field:

   ```go
   	// unstartedPairs is the set of (stage, assignee) pairs the previous unstarted
   	// queue pass published, so the next pass can delete the ones that vanished. It
   	// is a nil map — a valid empty set — until the first successful pass, which is
   	// why neither constructor initialises it. Single-goroutine: the metrics pass runs
   	// inline in Run's goroutine and never overlaps itself.
   	unstartedPairs map[unstartedPair]struct{}
   ```

   Do NOT modify `NewVaultScanner`: a nil map reads as an empty set, and requirement 4 allocates the new map after every completed pass.

2. **Create `pkg/scanner/unstarted_queue.go`** with the four-line BSD license header copied verbatim from `pkg/scanner/task_age.go`, `package scanner`, and the following content. Imports: `strings` and `time` only.

   ```go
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

   // publishUnstartedQueueCounts writes the depth and oldest-age gauges for every
   // pair present in counts, then deletes the series of every pair the previous pass
   // published and this pass did not see. Delete, never Reset: DeleteLabelValues is
   // scoped to this controller's own vault value, so another controller's series are
   // never touched.
   func (v *vaultScanner) publishUnstartedQueueCounts(
   	counts map[unstartedPair]int,
   	oldest map[unstartedPair]time.Duration,
   ) {
   	depth := v.metrics.UnstartedTasks()
   	oldestAge := v.metrics.UnstartedOldestAgeSeconds()
   	for pair, count := range counts {
   		depth.WithLabelValues(v.vaultName, pair.stage, pair.assignee).Set(float64(count))
   		oldestAge.WithLabelValues(v.vaultName, pair.stage, pair.assignee).
   			Set(float64(oldest[pair] / time.Second))
   	}
   	for pair := range v.unstartedPairs {
   		if _, present := counts[pair]; present {
   			continue
   		}
   		depth.DeleteLabelValues(v.vaultName, pair.stage, pair.assignee)
   		oldestAge.DeleteLabelValues(v.vaultName, pair.stage, pair.assignee)
   	}
   	v.unstartedPairs = make(map[unstartedPair]struct{}, len(counts))
   	for pair := range counts {
   		v.unstartedPairs[pair] = struct{}{}
   	}
   }
   ```

   Do not add a ticker, a goroutine, a context timeout, an error return, a retry, a second listing, a second read or any configuration read.

3. **Classify unstarted records in `pkg/scanner/metrics_facts.go`.** Add four fields to `type fileFacts`:

   ```go
   	// queuePair is the record's (stage, assignee) frontmatter values verbatim,
   	// read for every parsed record so the completion tracking added later can
   	// attribute a terminal record to the pair it completed in.
   	queuePair unstartedPair

   	// unstarted is true when the record is open, carries a non-empty queued_at
   	// and has no job started (job_started_at absent, empty or whitespace-only).
   	// unstartedQueuedAt is the parsed anchor and unstartedHasQueuedAt reports
   	// whether it parsed; an unparseable queued_at still counts toward depth but
   	// contributes no age.
   	unstarted            bool
   	unstartedQueuedAt    time.Time
   	unstartedHasQueuedAt bool
   ```

   In `factsOf(fmMap, content, updatedAt)`, after the existing census classification (`if pair, open := openTaskPairFromMap(fmMap); open { ... }`), add:

   ```go
   	facts.queuePair = unstartedPair{
   		stage:    stringField(fmMap, "stage"),
   		assignee: stringField(fmMap, "assignee"),
   	}
   	if unstarted, queuedAt, hasQueuedAt := unstartedFromMap(fmMap); unstarted {
   		facts.unstarted = true
   		facts.unstartedQueuedAt = queuedAt
   		facts.unstartedHasQueuedAt = hasQueuedAt
   	}
   ```

   A missing or non-string `stage`/`assignee` contributes the empty string; the record is still counted. No normalisation, no sentinel and no filtering.

4. **Fold unstarted facts into the existing single pass in `pkg/scanner/metrics_pass.go`.**

   - Add two fields to `type metricsTally`:

     ```go
     	unstartedCounts map[unstartedPair]int
     	unstartedOldest map[unstartedPair]time.Duration
     ```

   - Change `newMetricsTally` to take the unstarted capacity and allocate both maps:

     ```go
     func newMetricsTally(censusCapacity, unstartedCapacity int) *metricsTally {
     	return &metricsTally{
     		ageCounts:       make(map[metrics.TaskAgeBucket]int, len(metrics.AvailableTaskAgeBuckets)),
     		censusCounts:    make(map[openTaskPair]int, censusCapacity),
     		unstartedCounts: make(map[unstartedPair]int, unstartedCapacity),
     		unstartedOldest: make(map[unstartedPair]time.Duration),
     	}
     }
     ```

   - In `recomputeVaultMetrics`, update the constructor call and the `add` call:

     ```go
     	tally := newMetricsTally(len(v.openTaskPairs), len(v.unstartedPairs))
     ```

     ```go
     		tally.add(relPath, facts, now)
     ```

   - In `metricsTally.add`, after the census block (`if facts.censusOpen { ... }`) and before the capped-candidate block, add:

     ```go
     	if facts.unstarted {
     		t.unstartedCounts[facts.queuePair]++
     		if facts.unstartedHasQueuedAt {
     			age := now.Sub(facts.unstartedQueuedAt).Truncate(time.Second)
     			if age < 0 {
     				age = 0
     			}
     			if age > t.unstartedOldest[facts.queuePair] {
     				t.unstartedOldest[facts.queuePair] = age
     			}
     		}
     	}
     ```

   - In `recomputeVaultMetrics`, after `v.publishCensusCounts(tally.censusCounts)` and before the parked-probe gauge `Set`, add:

     ```go
     	v.publishUnstartedQueueCounts(tally.unstartedCounts, tally.unstartedOldest)
     ```

   The publish runs only after the whole loop and only on a completed pass: the existing early returns on a failed listing or a cancelled context must stay before it, so a failed listing writes nothing and the previous pass's values stay in place. One `now` (the pass clock) is already read once per pass and reused for every record — do not read the clock inside the loop.

5. **Create `pkg/scanner/unstarted_queue_internal_test.go`** with `package scanner`, the BSD license header, and a file comment stating why it is an internal spec: the pass is unexported and the specs read the package gauges through the process registry. Every spec uses a vault name unique to itself (for example `unstarted-classify`, `unstarted-depth`, `unstarted-labels`, `unstarted-age`, `unstarted-unparseable`, `unstarted-delete`, `unstarted-listfail`, `unstarted-broken`), because the gauges are package-level and every spec reads the same registry. State that reason in a comment above the `Describe`.

   Helpers — use these exact names, because prompt 3 reuses them:

   ```go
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
   ```

   Reuse `openTaskCensusRecord(lines ...string) string` from `pkg/scanner/open_task_census_internal_test.go` to build task files. Each spec calls `v.recomputeVaultMetrics(ctx)` and asserts `ok == true` unless it is the failed-listing spec.

   The specs, one per Acceptance Criterion:

   - **AC 4 — unstarted classification.** One record per clause, each in its own `(stage, assignee)` pair so a failure names the clause. Counted: `status: in_progress` with a recent `queued_at` and no `job_started_at`; a record with no `status` and a recent `queued_at`; `job_started_at: ""`; `job_started_at: " "`. Not counted: `job_started_at: "2026-12-29T00:00:00Z"`; no `queued_at`; `status: completed`; `status: aborted`; `status: hold`. Assert the counted pairs read depth `1` through `testutil.ToFloat64` and the excluded pairs are absent through `unstartedQueueAbsent`.
   - **AC 5 — depth per `(stage, assignee)` pair.** A board with two unstarted records at `stage: prod`, `assignee: github-update-go-agent`, one at `stage: dev`, `assignee: sentry-analyzer-agent`, and one at `stage: prod`, `assignee: sentry-analyzer-agent`. Assert depths `2`, `1` and `1` respectively.
   - **AC 6 — verbatim labels and empty label values.** One unstarted record carrying no `stage` and no `assignee` reads the pair `{stage="", assignee=""}` with depth `1`. A second spec with `stage: 42` and `assignee: [a]` (both non-string) also reads `{stage="", assignee=""}` with depth `1` and the record is still counted.
   - **AC 7 — oldest age.** A pair holding one unstarted record with `queued_at` two hours before now reads an oldest age of about `7200` (within a 2-second tolerance for the test's own clock read). Adding a second unstarted record in the same pair with `queued_at` three hours before now raises the oldest age to about `10800` — the maximum, not a sum or average. A pair whose only record has `queued_at` one hour in the future reads `0`. A pair whose record has `queued_at: "2026-01-01"` reads the age from midnight UTC on that date (within 2 seconds of `time.Since(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))`); an unquoted `queued_at: 2026-01-01` in a second pair reads the same value.
   - **AC 8 — unparseable `queued_at`.** A pair whose only unstarted record has `queued_at: "not-a-timestamp"` reads depth `1` and oldest age `0`.
   - **AC 13 — pair deletion scoped to this vault.** Seed a pair through a first pass, rewrite its record to `status: completed`, run a second pass, and assert `unstartedQueueAbsent(vault, stage, assignee)` is true (no gathered sample for that pair in either unstarted-queue family). Separately seed `metrics.New().UnstartedTasks().WithLabelValues("unstarted-other-vault", "prod", "agent").Set(7)` and `metrics.New().UnstartedOldestAgeSeconds().WithLabelValues("unstarted-other-vault", "prod", "agent").Set(9)` before the passes; after the second pass assert both still read `7` and `9`. Never call `Reset()`.
   - **AC 14 — failed listing writes nothing.** Seed a pair through one successful pass; read its depth and oldest age. Replace `v.ops.listFiles` with a function returning `os.ErrPermission`; run `recomputeVaultMetrics`; assert `ok` is false, both values are unchanged, and `v.unstartedPairs` still contains the pair.
   - **AC 15 — vault label verbatim.** A scanner constructed with `vaultName = "openclaw"` publishes the pair under `vault="openclaw"`; assert `unstartedQueueAbsent("private-agent", stage, assignee)` is true (no display name or slug mapping).
   - **Broken file skip.** A board with one good unstarted record plus a file with no frontmatter (`"# no frontmatter\n"`) and a file whose frontmatter will not unmarshal (`"---\nstatus: [unclosed\n---\n"`) publishes only the good record's pair with depth `1`; the broken files land in no pair.

6. **Do not change any existing spec, helper or production behaviour.** The task-age series, the open-task census, the parked-probe gauge, the stuck-planning gauge, the scan cycle and the identifier index are untouched by this prompt. Do not touch `init()` or `main.go`. Do not add a new ticker, listing, read or configuration surface.

</requirements>

<constraints>

- **Frozen label names and sources:** labels `vault`, `stage`, `assignee` in that declaration order. `vault` is the scanner's configured `VAULT_NAME` verbatim; `stage` and `assignee` are the record's own frontmatter values verbatim. No record identifier, path or filename ever becomes a label value.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent, empty or whitespace-only. A change to the definition is a cross-repo change.
- **Frozen clearing mechanism:** `DeleteLabelValues(vaultName, stage, assignee)` scoped to this controller's `vault` value. `Reset()` is forbidden — it clears every vault's series, and three controllers share one image.
- **Empty label values are published, not dropped.** A missing or non-string `stage` or `assignee` contributes `""` and the record is still counted — no normalisation, no sentinel, no filtering.
- **Single writer:** the series are written only by the metrics pass (`recomputeVaultMetrics`). `scanFiles`, `RunCycle` and the start-up index build must not `Set` them.
- **No vault writes from the recompute.** It uses the existing listing and read operations only; no pull, no scan, no write, no commit.
- **No new ticker, listing, read, goroutine or timeout.** The pass runs inline in `Run`'s goroutine and relies on the caller's context.
- **No configuration surface** — no env var, flag, interval knob or enable/disable switch. `main.go` is untouched by this prompt.
- **Existing behaviour untouched:** the task-age series, the open-task census, the stuck-planning gauge, the scan cycle, the identifier index, the capped-idle sweep and the escalation paths are unchanged.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
- Every new Go file carries the BSD license header used by the rest of the repo.

</constraints>

<verification>

Run from the repository root:

```bash
# the new symbols exist
grep -n 'unstartedFromMap\|publishUnstartedQueueCounts\|unstartedPair' pkg/scanner/unstarted_queue.go
grep -n 'unstartedPairs' pkg/scanner/vault_scanner.go

# the scanner writes through the accessors, never by metric name
! grep -qE 'agent_controller_unstarted_tasks|agent_controller_unstarted_oldest_age_seconds|agent_controller_unstarted_time_to_drain_seconds' pkg/scanner/*.go

# no new listing, ticker, Reset or configuration surface in the new file
! grep -q 'listFiles' pkg/scanner/unstarted_queue.go
! grep -q 'NewTicker' pkg/scanner/unstarted_queue.go
! grep -q 'Reset()' pkg/scanner/unstarted_queue.go
! grep -rqEi 'env:"[^"]*unstarted|arg:"[^"]*unstarted|UNSTARTED_INTERVAL|UNSTARTED_WINDOW' --include='*.go' .

# the specs and the package build
go test -count=1 -mod=mod ./pkg/scanner/...
go build -mod=mod ./...
```

Expected: the first two greps print the new symbols; the `! grep` absence checks succeed (no output); both `go` commands exit 0.

Then the full gate once, at the end:

```bash
make precommit
```

`make precommit` runs `ensure format generate test check addlicense`; `check` also runs `vulncheck osv-scanner trivy`, which query external vulnerability databases — a failure there is a database or dependency finding, not evidence against this change; report it verbatim and do not edit `.trivyignore` or `VULNCHECK_IGNORE`.

If `make precommit` exits non-zero, fix the failure, re-run only the failing target (`make lint`, `make test`, …), and report `"status":"failed"` unless the final `make precommit` exits 0.

Before finishing, re-run every command in `<verification>` and walk requirements 1-6 against the change: the new field is on the scanner struct, the classifier handles every clause of the unstarted definition, the depth and oldest-age gauges are published only after the whole loop, the deletion is scoped to `v.vaultName` with `DeleteLabelValues`, a failed listing writes nothing, and each spec uses its own vault name.

</verification>
