---
status: completed
spec: [025-unstarted-queue-metrics]
summary: Added cross-pass completion tracking with a trailing 3600-second window and published agent_controller_unstarted_time_to_drain_seconds for every present pair, with focused specs covering AC 9, 10, 12 and 16, plus the CHANGELOG entry
execution_id: 04bd733b-cf19-5634-bd5d-88547f460074-exec-062-spec-025-time-to-drain
dark-factory-version: dev
created: "2026-12-29T02:10:00Z"
queued: "2026-12-29T01:57:39Z"
started: "2026-12-29T01:57:40Z"
completed: "2026-12-29T02:02:48Z"
branch: dark-factory/unstarted-queue-metrics
task: 04bd733b-cf19-5634-bd5d-88547f460074
---

# Track completions and publish unstarted time to drain

<summary>

- The metrics pass now remembers which records were open in the previous pass and recognises a record that turned terminal in this pass as a completion.
- Completions are kept in memory with the pass clock and the record's `(stage, assignee)` pair; they do not survive a restart.
- The trailing completion window is a fixed 3600 seconds; older completions are pruned on every pass.
- The time-to-drain gauge for a pair is its unstarted depth times 3600 divided by the completions observed in the trailing window.
- When a pair has depth greater than zero and no completion was observed in the trailing window, time to drain is `+Inf`.
- A record is matched across passes by `task_identifier` when non-empty and by its vault-relative path otherwise, so a renamed record still counts as one completion.
- A record that was on hold in the previous pass, or terminal in both passes, is not a completion; a record that moves to hold is not a completion either.
- A failed listing records no completion and leaves the previous-pass state and the previous values untouched.
- The three series are written only by the existing metrics pass — never by the scan cycle, the single-cycle entry point or the start-up index build.
- Focused internal specs cover the arithmetic, every completion definition clause, the window expiry, the `+Inf` cases and the single-writer negatives.

</summary>

<objective>

Add cross-pass completion observation and the trailing 3600-second completion window to the existing single metrics pass, publish `agent_controller_unstarted_time_to_drain_seconds` for every present `(stage, assignee)` pair (and delete it for pairs that vanished), and prove it with focused internal specs for Acceptance Criteria 9, 10, 11, 12 and 16 (spec 025, Desired Behavior 5 and 7).

</objective>

<context>

This repo has no root `CLAUDE.md`; the global YOLO container `CLAUDE.md` (already in your context) governs project conventions.

Read the spec: `specs/in-progress/025-unstarted-queue-metrics.md` — Desired Behavior 5 and 7, Acceptance Criteria 9, 10, 11, 12 and 16, Constraints ("Frozen window", "Single writer", "No vault writes from the recompute", "The pass runs inline in `Run`'s goroutine and the completion state is single-goroutine: no locking is added"), Failure Modes rows 1, 7, 8, 9, 11 and 12, and the "Suggested Decomposition" table (this prompt is row 3).

DEPENDENCY — prompt 2 must have shipped before this prompt runs, because this prompt extends the pass and publish function it added. Verify first:

```bash
grep -n 'func (v \*vaultScanner) publishUnstartedQueueCounts' pkg/scanner/unstarted_queue.go
grep -n 'unstartedCounts' pkg/scanner/metrics_pass.go
grep -n 'UnstartedTimeToDrainSeconds() \*prometheus.GaugeVec' pkg/metrics/metrics.go
```

Expect all three lines. If any returns nothing, STOP and report `status: failed` with message `"unstarted queue depth pass not yet deployed (prompt 2)"` — do not build completion tracking on a pass that does not exist.

Read these files before writing anything:

- `pkg/scanner/unstarted_queue.go` — the file prompt 2 added: `unstartedPair`, `unstartedFromMap`, `queuedAtOf`, `jobStarted`, `publishUnstartedQueueCounts`.
- `pkg/scanner/metrics_pass.go` — `recomputeVaultMetrics`, `metricsTally`, `newMetricsTally`, `metricsTally.add`.
- `pkg/scanner/metrics_facts.go` — `fileFacts`, `factsOf`, `factsFor`; note `facts.censusOpen` is already the "open" set (status neither `completed`, `aborted` nor `hold`).
- `pkg/scanner/vault_scanner.go` — the `vaultScanner` struct (fields `unstartedPairs`, `openTaskPairs`, `metricsFacts`), `Run` (the metrics ticker arm calls `sweepCappedIdle`, which calls `recomputeVaultMetrics`), `RunCycle`, `scanFiles`, `buildIndex`, and `NewVaultScanner`.
- `pkg/scanner/unstarted_queue_internal_test.go` — the helpers prompt 2 added: `unstartedQueueScanner`, `unstartedQueueAbsent`, `unstartedQueueGathered`, `unstartedQueueDepth`, `unstartedQueueOldest`, `unstartedQueueQueuedAt`; and `openTaskCensusRecord` from `pkg/scanner/open_task_census_internal_test.go`.
- `pkg/scanner/open_task_census_ticker_internal_test.go` — the `RunCycle` / `Run` single-writer sentinel spec pattern and `newTaskAgeTickerGitClient` (defined in `pkg/scanner/task_age_ticker_internal_test.go`, same `package scanner` test binary).
- `pkg/scanner/scanner_suite_test.go` — the suite entry point. Internal spec files declare `package scanner`; keep `package scanner`.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md` — Ginkgo/Gomega suite files and table-test conventions.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-prometheus-metrics-guide.md` — gauge vectors, `DeleteLabelValues`, label cardinality.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md` — `funlen` 80 lines / 50 statements, `nestif` 4, `gocognit` 20, `golines --max-len=100`, license headers.

Environment facts that shape this prompt:

- Do NOT run `kubectl*`, `docker`, `make build`, `make buca`, `gh`, or any deploy command.
- Do NOT commit. dark-factory owns git.
- The container's `.git` may be masked; do not rely on any `git` command for verification — use the filesystem greps and Go commands below instead.
- The negative evidence for AC 16 is `grep -nE 'agent_controller_unstarted_tasks|agent_controller_unstarted_oldest_age_seconds|agent_controller_unstarted_time_to_drain_seconds' pkg/scanner/*.go` returning no lines. That glob includes `_test.go` files, so **never write any of the three metric names as a string literal anywhere in `pkg/scanner/`** — reach the gauges through `metrics.New().UnstartedTasks()` / `UnstartedOldestAgeSeconds()` / `UnstartedTimeToDrainSeconds()` and locate families by their label set, as prompt 2's `unstartedQueueFamily` helper does.

</context>

<requirements>

All production changes extend the files from prompt 2 (`pkg/scanner/unstarted_queue.go`, `pkg/scanner/metrics_facts.go`, `pkg/scanner/metrics_pass.go`, `pkg/scanner/vault_scanner.go`). The new specs go in `pkg/scanner/unstarted_time_to_drain_internal_test.go` with `package scanner`.

1. **Add a pass-clock seam to `vaultScanner`.** In `pkg/scanner/vault_scanner.go`, add one field to `type vaultScanner struct`, immediately after `unstartedPairs`:

   ```go
   	// nowFunc overrides the metrics pass clock when non-nil. It exists only so
   	// specs can drive consecutive passes with controlled clocks (trailing-window
   	// expiry); production leaves it nil and the pass reads time.Now() once per pass.
   	nowFunc func() time.Time
   ```

   In `pkg/scanner/metrics_pass.go`, add:

   ```go
   // passClock returns the clock for one metrics pass. A nil nowFunc uses time.Now;
   // the field exists so a spec can drive consecutive passes with controlled clocks
   // (trailing-window expiry). One call per pass: the returned instant is reused for
   // every record in that pass.
   func (v *vaultScanner) passClock() time.Time {
   	if v.nowFunc != nil {
   		return v.nowFunc()
   	}
   	return time.Now()
   }
   ```

   In `recomputeVaultMetrics`, replace `now := time.Now()` with `now := v.passClock()`. Do not change the clock read in `recomputeTaskAgeMetrics` or `recomputeOpenTaskCensus`.

2. **Add the completion state to the scanner struct.** In `pkg/scanner/vault_scanner.go`, immediately after the `nowFunc` field, add:

   ```go
   	// unstartedPreviousOpen is the set of record identities (task_identifier when
   	// non-empty, else vault-relative path) that were open in the previous successful
   	// metrics pass. A record terminal now and present here is one completion. Nil
   	// until the first successful pass. Single-goroutine.
   	unstartedPreviousOpen map[string]struct{}

   	// unstartedCompletions is the in-memory trailing completion history, pruned to
   	// unstartedCompletionWindow on every successful pass. It does not survive a
   	// restart. Single-goroutine.
   	unstartedCompletions []unstartedCompletion
   ```

   Do NOT modify `NewVaultScanner`. Do not add a mutex: the metrics pass runs inline in `Run`'s goroutine and never overlaps itself.

3. **Add the window, completion type, pruning and arithmetic to `pkg/scanner/unstarted_queue.go`.** Add `math` to the imports (the file already imports `strings` and `time`). Add:

   ```go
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
   ```

   Update `publishUnstartedQueueCounts` to take the trailing completion history and publish the third series:

   ```go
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
   ```

   The pair deletion now removes all three series for a vanished pair, still scoped to `v.vaultName` with `DeleteLabelValues` — never `Reset`.

4. **Add the identity and terminal flags to `fileFacts` in `pkg/scanner/metrics_facts.go`.** Add two fields to `type fileFacts`:

   ```go
   	// taskIdentifier is the record's task_identifier frontmatter value, "" when
   	// missing or non-string. It is the identity a completion is matched on when
   	// non-empty, falling back to the vault-relative path when empty.
   	taskIdentifier string

   	// terminal is a completed or aborted record: terminal now after open in the
   	// previous pass is one completion. "hold" is not terminal here.
   	terminal bool
   ```

   In `factsOf`, near the top after `facts := fileFacts{updatedAt: updatedAt}`, add:

   ```go
   	facts.taskIdentifier = stringField(fmMap, "task_identifier")
   	status := stringField(fmMap, "status")
   	facts.terminal = status == "completed" || status == "aborted"
   ```

   Do not change `facts.censusOpen`; it is already the open set (status neither `completed`, `aborted` nor `hold`) and is the previous-pass open state a completion is matched against.

5. **Observe completions in `pkg/scanner/metrics_pass.go`.**

   - Add two fields to `type metricsTally`:

     ```go
     	unstartedOpen        map[string]struct{}
     	unstartedCompletions []unstartedCompletion
     ```

   - In `newMetricsTally`, add `unstartedOpen: make(map[string]struct{}),` to the returned literal.

   - Change `metricsTally.add` to take the previous pass's open set:

     ```go
     func (t *metricsTally) add(
     	relPath string,
     	facts fileFacts,
     	now time.Time,
     	previousOpen map[string]struct{},
     ) {
     ```

     and update its one call site in `recomputeVaultMetrics` to `tally.add(relPath, facts, now, v.unstartedPreviousOpen)`.

   - In `metricsTally.add`, after the unstarted depth block added by prompt 2 and before the capped-candidate block, add:

     ```go
     	identity := facts.taskIdentifier
     	if identity == "" {
     		identity = relPath
     	}
     	if facts.censusOpen {
     		t.unstartedOpen[identity] = struct{}{}
     	}
     	if facts.terminal {
     		if _, wasOpen := previousOpen[identity]; wasOpen {
     			t.unstartedCompletions = append(
     				t.unstartedCompletions,
     				unstartedCompletion{at: now, pair: facts.queuePair},
     			)
     		}
     	}
     ```

     A record that was on `hold` in the previous pass is not in `previousOpen` because `hold` is not open; a record terminal in both passes is not in `previousOpen`; a record open in both passes is not terminal now; the first pass has a nil `previousOpen`. A renamed record with the same non-empty `task_identifier` matches by that identifier rather than by path.

   - In `recomputeVaultMetrics`, immediately after `v.metricsFacts = next` (and therefore only on a completed pass, after the loop's early returns for a failed listing or a cancelled context), add:

     ```go
     	v.unstartedCompletions = pruneUnstartedCompletions(
     		append(v.unstartedCompletions, tally.unstartedCompletions...),
     		now,
     	)
     	v.unstartedPreviousOpen = tally.unstartedOpen
     ```

     and replace the prompt-2 publish call with:

     ```go
     	v.publishUnstartedQueueCounts(
     		tally.unstartedCounts,
     		tally.unstartedOldest,
     		v.unstartedCompletions,
     	)
     ```

     A failed listing returns before this block, so it neither records a completion nor updates `v.unstartedPreviousOpen` nor prunes the history; the previous values and previous-pass state stay in place.

6. **Create `pkg/scanner/unstarted_time_to_drain_internal_test.go`** with `package scanner`, the BSD license header, and a file comment explaining that the pass is unexported and the specs read the package gauges. Use vault names unique to each spec (`unstarted-drain-arithmetic`, `unstarted-first-pass`, `unstarted-transition`, `unstarted-terminal-both`, `unstarted-hold-move`, `unstarted-hold-to-completed`, `unstarted-rename`, `unstarted-window`, `unstarted-runcycle`, `unstarted-run-zero`). Reuse prompt 2's `unstartedQueueScanner`, `unstartedQueueAbsent`, `unstartedQueueDepth`, `unstartedQueueOldest`, `unstartedQueueQueuedAt`, `openTaskCensusRecord`, and the shared `newTaskAgeTickerGitClient`.

   Add these helpers:

   ```go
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
   ```

   The specs:

   - **AC 9 — time-to-drain arithmetic.** A board with six unstarted records in one pair (`stage: prod`, `assignee: github-update-go-agent`). First pass reads depth `6` and time-to-drain `math.Inf(1)`. Rewrite two records to `status: completed` (keeping the pair); second pass reads depth `4` and time-to-drain `7200` (`4 × 3600 ÷ 2`).
   - **AC 10 — first pass records no completion.** A board holding one already-completed record and one unstarted record in the same pair. After the first pass, depth is `1` and time-to-drain is `math.Inf(1)` — the completed record was not open in any previous pass, so it is not a completion.
   - **AC 10 — open-to-terminal transition counts once.** A board with two unstarted records in one pair. First pass: depth `2`, time-to-drain `math.Inf(1)`. Rewrite one to `status: completed`; second pass: depth `1`, time-to-drain `3600` (one completion; the record still open in both passes is not a completion, so the count is `1`, not `2`).
   - **AC 10 — terminal in both passes is not a completion.** A board with one completed record and one unstarted record in one pair. Two consecutive passes over the unchanged board both read depth `1` and time-to-drain `math.Inf(1)`.
   - **AC 10 — moving to hold is not a completion.** A board with two unstarted records in one pair. First pass: depth `2`. Rewrite one to `status: hold`; second pass: depth `1` and time-to-drain `math.Inf(1)` (the held record left the unstarted set and its transition is not a completion).
   - **AC 10 — hold in the previous pass is not open.** A board with one record at `status: hold` and one unstarted record in one pair. First pass: depth `1`. Rewrite the held record to `status: completed`; second pass: depth `1` and time-to-drain `math.Inf(1)` (the record was not open in the previous pass, so it is not a completion).
   - **AC 10 — a renamed record still counts as one completion.** First pass: `tasks/old.md` with `task_identifier: 11111111-1111-4111-8111-111111111111`, `status: in_progress`, pair `prod`/`agent`, plus `tasks/keep.md` with a different identifier, `status: in_progress`, same pair. Depth `2`, time-to-drain `math.Inf(1)`. Between passes delete `tasks/old.md` and add `tasks/new.md` with the same `task_identifier` and `status: completed`, same pair. Second pass: depth `1` and time-to-drain `3600` (one completion, matched by `task_identifier` across the rename).
   - **AC 12 — a completion older than the window expires.** Use `v.nowFunc` to drive a controlled clock. Board: two unstarted records in one pair, with `queued_at` one hour before the first clock value. Pass 1 at `T`: depth `2`, time-to-drain `math.Inf(1)`. Advance the clock one minute and rewrite one record to `status: completed`; pass 2: depth `1`, time-to-drain `3600`. Advance the clock by another `3601 * time.Second`; pass 3: depth `1`, time-to-drain `math.Inf(1)` — the completion is older than `3600 seconds` and pruned.
   - **AC 16 — `RunCycle` never writes the three series.** Seed a sentinel (`424242.0`) into each of `metrics.New().UnstartedTasks()`, `UnstartedOldestAgeSeconds()` and `UnstartedTimeToDrainSeconds()` at `(vault, "prod", "agent")`. Build a scanner with `NewVaultScanner(git, "tasks", 0, make(chan struct{}), metrics.New(), true, vault, 0)` over a git fake holding one unstarted record (`unstartedTickerRecord` with a valid UUID). Call `vs.RunCycle(ctx, make(chan ScanResult, 1))`. Read all three samples back through `testutil.ToFloat64` and assert each equals the sentinel.
   - **AC 16 — `Run` with non-positive intervals never writes the three series.** Seed the three sentinels at a second vault. Build `NewVaultScanner(git, "tasks", 0, make(chan struct{}), metrics.New(), true, vault, 0)` over a git fake holding one unstarted record. Start `vs.Run(runCtx, make(chan ScanResult, 1))` in a goroutine, wait until `vs.Resolve(ctx, "11111111-1111-4111-8111-111111111111")` returns `"tasks/open.md"` (proving the start-up index build ran), cancel the context, wait for `Run` to return nil, and assert all three sentinels are unchanged.

7. **Do not change any existing spec, helper or production behaviour.** The task-age series, the open-task census, the parked-probe gauge, the stuck-planning gauge, the scan cycle, the capped-idle sweep and the identifier index are untouched by this prompt. Do not touch `init()` or `main.go`. Do not add a new ticker, listing, read or configuration surface.

</requirements>

<constraints>

- **Frozen window:** the trailing completion window is a package constant of 3600 seconds. No environment variable, flag, chart value or other configuration surface sets it or disables the series.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent, empty or whitespace-only. A completion is a record open in the previous pass and terminal (`completed` or `aborted`) in this pass.
- **Frozen label names and sources:** labels `vault`, `stage`, `assignee`. `vault` is the scanner's configured `VAULT_NAME` verbatim; `stage` and `assignee` are the record's own frontmatter values verbatim.
- **Single writer:** the series are written only by the metrics pass (`recomputeVaultMetrics`). `scanFiles`, `RunCycle` and the start-up index build must not `Set` them.
- **No vault writes from the recompute.** It uses the existing listing and read operations only; no pull, no scan, no write, no commit.
- **No new ticker, listing, read, goroutine, timeout or lock.** The pass runs inline in `Run`'s goroutine and the completion state is single-goroutine.
- **Completion history is in memory only** and does not survive a restart; a pass whose listing fails neither records a completion nor updates the previous-pass state.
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
grep -n 'unstartedCompletionWindow\|pruneUnstartedCompletions\|unstartedTimeToDrain\|passClock' pkg/scanner/unstarted_queue.go pkg/scanner/metrics_pass.go

# the scanner writes through the accessors, never by metric name
! grep -qE 'agent_controller_unstarted_tasks|agent_controller_unstarted_oldest_age_seconds|agent_controller_unstarted_time_to_drain_seconds' pkg/scanner/*.go

# no new listing, ticker, Reset or configuration surface
! grep -q 'listFiles' pkg/scanner/unstarted_queue.go
! grep -q 'NewTicker' pkg/scanner/unstarted_queue.go
! grep -q 'Reset()' pkg/scanner/unstarted_queue.go
! grep -rqEi 'env:"[^"]*unstarted|arg:"[^"]*unstarted|UNSTARTED_INTERVAL|UNSTARTED_WINDOW' --include='*.go' .

# the specs and the package build
go test -count=1 -mod=mod ./pkg/scanner/...
go build -mod=mod ./...
```

Expected: the first grep prints the new symbols; every `! grep` absence check succeeds (no output); both `go` commands exit 0.

Then the full gate once, at the end:

```bash
make precommit
```

`make precommit` runs `ensure format generate test check addlicense`; `check` also runs `vulncheck osv-scanner trivy`, which query external vulnerability databases — a failure there is a database or dependency finding, not evidence against this change; report it verbatim and do not edit `.trivyignore` or `VULNCHECK_IGNORE`.

If `make precommit` exits non-zero, fix the failure, re-run only the failing target (`make lint`, `make test`, …), and report `"status":"failed"` unless the final `make precommit` exits 0.

Before finishing, re-run every command in `<verification>` and walk requirements 1-7 against the change: the completion state is single-goroutine, the window is a 3600-second constant, the arithmetic is depth × 3600 ÷ trailing count with `+Inf` on zero, a failed listing leaves state untouched, the third series is deleted for vanished pairs scoped to `v.vaultName`, and each spec uses its own vault name.

</verification>
