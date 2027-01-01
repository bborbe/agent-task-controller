---
status: completed
spec: [026-start-rate-time-to-drain]
summary: Replaced completion-based trailing history with start observation in the scanner metrics pass, renamed window helpers to start names, added the started fact, rewrote the focused specs for the start-rate contract, and recorded the change in CHANGELOG.md.
execution_id: e7b20da8-8a8c-507a-b074-b61e999fc152-exec-064-spec-026-start-rate-tracking
dark-factory-version: dev
created: "2027-01-01T17:30:00Z"
queued: "2027-01-01T16:34:34Z"
started: "2027-01-01T16:34:35Z"
completed: "2027-01-01T16:44:12Z"
branch: dark-factory/start-rate-time-to-drain
task: e7b20da8-8a8c-507a-b074-b61e999fc152
---

# Track starts instead of completions for unstarted time to drain

<summary>

- The time-to-drain figure now divides the unstarted queue depth by the number of jobs that started in the trailing hour, not the number that completed.
- A job counts as started when a task was waiting unstarted at the previous metrics pass and now carries a job start timestamp.
- Each start is credited to the stage and assignee pair the task was waiting in, not the pair it carries once the job has run.
- A task that was waiting and is now completed or aborted with a job start timestamp still counts as one start.
- A task that moved to hold is not a start, and a task never seen waiting (for example right after a restart) is not a start either.
- A start is matched across passes by its task identifier, falling back to its path, so a renamed task still counts once.
- Starts are kept in memory for a trailing hour only, older starts drop out, and a queue with waiting tasks but no observed start still reads positive infinity.
- A failed listing records no start and leaves the previous pass's state untouched.
- Existing queue depth, oldest age, pair deletion and single-writer behaviour are unchanged.
- Focused specs cover the arithmetic, every start-definition clause, the previous-pair attribution and the window expiry.

</summary>

<objective>

Replace the completion-based trailing history in the metrics pass with start observation — a record that was unstarted in the previous successful pass and carries a non-empty `job_started_at` in this pass, attributed to the previous-pass `(stage, assignee)` pair — so `agent_controller_unstarted_time_to_drain_seconds` reads depth × 3600 ÷ starts observed in the trailing 3600 seconds and no longer reads `+Inf` through a burst drain (spec 026, Desired Behavior 1–4, AC 2–AC 6).

</objective>

<context>

This repo has no root `CLAUDE.md`; the global YOLO container `CLAUDE.md` (already in your context) governs project conventions.

Read the spec: `specs/in-progress/026-start-rate-time-to-drain.md` — Summary, Goal, Desired Behavior 1–5, Acceptance Criteria 2–6 and 10, Constraints, Failure Modes, and the "Suggested Decomposition" table (this prompt is row 1).

Read these files fully before changing anything:

- `pkg/scanner/unstarted_queue.go` — `unstartedCompletionWindow`, `unstartedCompletion`, `pruneUnstartedCompletions`, `unstartedTimeToDrain`, `unstartedPair`, `unstartedFromMap`, `queuedAtOf`, `jobStarted`, `publishUnstartedQueueCounts`. This is the file whose window helpers and history type you rename.
- `pkg/scanner/metrics_pass.go` — `recomputeVaultMetrics`, `metricsTally`, `newMetricsTally`, `metricsTally.add`, `addUnstarted`. The current completion observation is in `add` (it compares `facts.terminal` against `previousOpen` and attributes the completion to `facts.queuePair`) and the history is pruned and assigned in `recomputeVaultMetrics`.
- `pkg/scanner/metrics_facts.go` — `fileFacts`, `factsOf`, `factsFor`. `facts.queuePair` is the record's `(stage, assignee)` frontmatter pair, `facts.taskIdentifier` is its `task_identifier`, `facts.terminal` is only used by the completion observation, `facts.unstarted` is the unstarted definition, and `facts.censusOpen` is the wider open set.
- `pkg/scanner/vault_scanner.go` — the `vaultScanner` struct fields `unstartedPairs`, `nowFunc`, `unstartedPreviousOpen`, `unstartedCompletions`, `metricsFacts`, and the constructor `NewVaultScanner` (do not change any constructor signature).
- `pkg/scanner/unstarted_time_to_drain_internal_test.go` — the file you rewrite. Its helpers are `unstartedQueueTimeToDrain`, `unstartedQueueRecord`, `unstartedTickerRecord`, `unstartedRecordID`; it also holds the two single-writer specs (`never writes the three series from RunCycle`, `never writes the three series from Run with non-positive intervals`) that must survive the rewrite.
- `pkg/scanner/unstarted_queue_internal_test.go` — `unstartedQueueScanner` (the in-memory scanner builder whose `listFiles` iterates the map live, so a spec can rewrite a file between passes), `unstartedQueueAbsent`, `unstartedQueueDepth`, `unstartedQueueOldest`, `unstartedQueueQueuedAt`; and `openTaskCensusRecord` from `pkg/scanner/open_task_census_internal_test.go` (builds a task file from raw frontmatter lines). Do NOT edit these files; they must pass unchanged (AC 10).
- `pkg/scanner/metrics_pass_internal_test.go` — the equivalence and failure specs for the same pass; do NOT edit it.
- `pkg/metrics/metrics.go` — the frozen `UnstartedTimeToDrainSeconds` declaration (`Name`, `Help`, labels). Do NOT edit this file in this prompt; the metric definition update is prompt 2.

Reference guides (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md`

Environment facts that shape this prompt:

- The execution container's `.git` is masked. Do NOT run any `git` command anywhere in this prompt — a failed `git` command reads as a pass. Use the filesystem checks in `<verification>`.
- Do NOT run `kubectl*`, `docker`, `make build`, `make buca`, `gh`, or any deploy command.
- Pass `ROOTDIR=/workspace` on every `make` call (with no working `.git` the default `ROOTDIR` is empty).
- Do NOT commit. dark-factory owns git.

</context>

<requirements>

All production edits are in `pkg/scanner/unstarted_queue.go`, `pkg/scanner/metrics_pass.go`, `pkg/scanner/metrics_facts.go` and `pkg/scanner/vault_scanner.go`; the test rewrite is in `pkg/scanner/unstarted_time_to_drain_internal_test.go`. No other file changes.

1. **Rename the window and history helpers in `pkg/scanner/unstarted_queue.go`.** Keep the behaviour identical except for the names and the wording of the comments:

   - `const unstartedCompletionWindow = 3600 * time.Second` → `const unstartedStartWindow = 3600 * time.Second`. It stays a package constant — no env var, flag or chart value sets or disables it. Comment: the trailing window over which starts are counted.
   - `type unstartedCompletion struct { at time.Time; pair unstartedPair }` → `type unstartedStart struct { at time.Time; pair unstartedPair }`. Comment: one observed start — the pass clock that observed the record start and the `(stage, assignee)` pair it was unstarted in.
   - `func pruneUnstartedCompletions(history []unstartedCompletion, now time.Time) []unstartedCompletion` → `func pruneUnstartedStarts(history []unstartedStart, now time.Time) []unstartedStart`. Same logic: keep every start whose recorded time lies within `unstartedStartWindow` before `now`; a future timestamp (a backwards clock jump) stays in the window until the clock catches up.
   - `func unstartedTimeToDrain(depth int, completions int) float64` → `func unstartedTimeToDrain(depth int, starts int) float64`. `starts <= 0` returns `math.Inf(1)`; otherwise `float64(depth) * unstartedStartWindow.Seconds() / float64(starts)`. Comment: depth × 3600 ÷ starts observed in the trailing window, or `+Inf` when no start was observed in the window.
   - `func (v *vaultScanner) publishUnstartedQueueCounts(counts map[unstartedPair]int, oldest map[unstartedPair]time.Duration, completions []unstartedCompletion)` → third parameter `starts []unstartedStart` (the trailing-count loop reads `start.pair`). Keep the Set/DeleteLabelValues body, the `v.unstartedPairs` bookkeeping and the pair scoping byte-identical.
   - Leave `unstartedFromMap`, `queuedAtOf`, `jobStarted`, `unstartedPair` unchanged (the frozen unstarted definition).

2. **Add the started fact to `fileFacts` in `pkg/scanner/metrics_facts.go`.**

   - Add an unexported field `started bool` to `fileFacts` with a doc comment: true when the record carries a non-empty `job_started_at` and is not on hold (`status: hold`). A record completed or aborted with `job_started_at` set is `started`; a record that moved to `hold` is not, even when `job_started_at` is set.
   - In `factsOf`, `status := stringField(fmMap, "status")` already exists. Replace `facts.terminal = status == "completed" || status == "aborted"` with `facts.started = jobStarted(fmMap) && status != "hold"`. `jobStarted` is the existing helper in `pkg/scanner/unstarted_queue.go` (non-empty string after `TrimSpace`, true for any other non-nil type, false for absent/null/empty). Keep `factsOf` pure — no clock read, no I/O.
   - Remove the `terminal bool` field from `fileFacts`: its only reader (the completion observation in `metricsTally.add`) is removed in requirement 4, and the `unused` linter flags an unread unexported field.
   - Update the doc comments on `fileFacts.queuePair` and `fileFacts.taskIdentifier` so they describe start tracking, not completion tracking (the pair a start is attributed to is the previous pass's `queuePair`; the identity a start is matched on is `taskIdentifier` when non-empty, else the vault-relative path). No occurrence of the word `completion` may remain in `pkg/scanner/metrics_facts.go`.

3. **Replace the previous-pass open set with previous-pass unstarted pairs in `pkg/scanner/vault_scanner.go`.**

   - Replace the field `unstartedPreviousOpen map[string]struct{}` with `unstartedPrevious map[string]unstartedPair`: the record identity (`task_identifier` when non-empty, else the vault-relative path) mapped to the `(stage, assignee)` pair the record was unstarted in during the previous successful metrics pass. Nil until the first successful pass. Single-goroutine; no locking is added.
   - Replace the field `unstartedCompletions []unstartedCompletion` with `unstartedStarts []unstartedStart`: the in-memory trailing start history, pruned to `unstartedStartWindow` on every successful pass. It does not survive a restart.
   - Rewrite the doc comments above both fields to describe starts and the previous-pass pair, not completions.

4. **Observe starts in `pkg/scanner/metrics_pass.go`.**

   - In `metricsTally`, replace `unstartedOpen map[string]struct{}` with `unstartedPrevious map[string]unstartedPair`, and replace `unstartedCompletions []unstartedCompletion` with `unstartedStarts []unstartedStart`.
   - In `newMetricsTally`, initialise `unstartedPrevious: make(map[string]unstartedPair)`. Keep the existing `unstartedCounts` and `unstartedOldest` maps, the capacity arguments and every other field untouched (the `unstartedOpen` field is replaced by `unstartedPrevious`).
   - Change the signature to `func (t *metricsTally) add(relPath string, facts fileFacts, now time.Time, previous map[string]unstartedPair)`. Keep the skipped-file early return, the stuck-planning, parked-probe, age, census and `addUnstarted` folds exactly as they are. Replace the completion block (the `facts.terminal` / `previousOpen` block after `addUnstarted`) with:

     - `identity := facts.taskIdentifier`; if `identity == ""` then `identity = relPath` (same fallback as today).
     - If `previousPair, wasUnstarted := previous[identity]; wasUnstarted && facts.started`, append `unstartedStart{at: now, pair: previousPair}` to `t.unstartedStarts`. The pair is the previous pass's pair — the pool the start drains — not `facts.queuePair`.
     - If `facts.unstarted`, record `t.unstartedPrevious[identity] = facts.queuePair` (this pass's pair, for the next pass's attribution). Note this replaces the old `if facts.censusOpen { t.unstartedOpen[identity] = struct{}{} }` — the previous-pass state is the unstarted definition (`facts.unstarted`), not the wider open set (`facts.censusOpen`), so an open record without `queued_at` never enters `unstartedPrevious`.
     - A record that was unstarted in the previous pass and is unstarted again in this pass has `facts.started == false` and records no start; a record unstarted in the previous pass and carrying `job_started_at` in this pass records exactly one start, whether its status in this pass is `in_progress`, `completed` or `aborted`; a record moved to `hold` has `facts.started == false`.
   - In `recomputeVaultMetrics`, change the call to `tally.add(relPath, facts, now, v.unstartedPrevious)`; after the loop set `v.unstartedStarts = pruneUnstartedStarts(append(v.unstartedStarts, tally.unstartedStarts...), now)` and `v.unstartedPrevious = tally.unstartedPrevious`; pass `v.unstartedStarts` as the third argument to `publishUnstartedQueueCounts`.
   - The failed-listing early return (`if err != nil { glog.Warningf(...); return nil, 0, 0, false }`) stays before this block, so a failed listing records no start, prunes nothing and leaves `v.unstartedPrevious` and `v.unstartedStarts` untouched. The per-file `ctx.Done()` early return stays where it is.
   - Update the doc comments in `metrics_pass.go` that describe the previous-pass state or the trailing history so no occurrence of the word `completion` remains in the file.

5. **Rewrite `pkg/scanner/unstarted_time_to_drain_internal_test.go` for the start-rate contract.** Keep the license header and `package scanner`. Keep the helpers `unstartedQueueTimeToDrain`, `unstartedTickerRecord`, `unstartedRecordID`; extend `unstartedQueueRecord` with a variadic `extra ...string` appended to the `openTaskCensusRecord` lines so a spec can add `job_started_at: "<timestamp>"` (e.g. `unstartedQueueRecord(id, status, stage, assignee, queuedAt, `job_started_at: "2026-12-29T00:00:00Z"`)`). Every `It` uses its own unique vault name so absence and value assertions are order-independent. Read every value through `testutil.ToFloat64(metrics.New().UnstartedTimeToDrainSeconds().WithLabelValues(vault, stage, assignee))`, and depth through `unstartedQueueDepth`; a pair that has no unstarted record in the asserted pass has no series, and `WithLabelValues` would create a zero series — never assert on a pair with depth 0 (see 5i).

   The rewritten file must contain these specs:

   a. **Arithmetic (AC 2).** Six unstarted records in one pair `(prod, github-update-go-agent)`, distinct `task_identifier`s, `queued_at` one hour before the pass clock. Pass 1: depth `6`, time-to-drain `math.Inf(1)`. Rewrite two of them to carry a non-empty `job_started_at` (still `status: in_progress`, same pair and `queued_at`). Pass 2: depth `4`, time-to-drain `7200.0` (4 × 3600 ÷ 2 starts).

   b. **First pass records no start (AC 3, AC 4).** A board with one record that already carries `job_started_at` set (never observed unstarted) and one unstarted record in the same pair. Pass 1: depth `1`, time-to-drain `math.Inf(1)`.

   c. **Unstarted → started transition counts once (AC 4).** Two unstarted records in one pair. Pass 1: depth `2`, `math.Inf(1)`. Rewrite one to carry `job_started_at` (still `status: in_progress`). Pass 2: depth `1`, time-to-drain `3600.0` (one start; the record still unstarted in both passes is not a start).

   d. **Terminal in both passes is not a start (AC 4).** A board with one `status: completed` record that carries a non-empty `job_started_at` and one unstarted record in the pair. Two consecutive passes over the unchanged board: depth `1` and `math.Inf(1)` on both.

   e. **Unstarted in both passes is not a start (AC 4).** Two unstarted records unchanged over two passes: depth `2` and `math.Inf(1)` on both.

   f. **Moving to hold is not a start (AC 4).** Pass 1: two unstarted records in one pair. Pass 2: rewrite one to `status: hold` **and** `job_started_at` set — the timestamp is present so the hold status is what excludes it, not the missing timestamp. Pass 2: depth `1`, time-to-drain `math.Inf(1)`.

   g. **Unstarted → completed with `job_started_at` counts one start (AC 4).** Pass 1: two unstarted records. Pass 2: rewrite one to `status: completed` with `job_started_at` set, leaving the other unstarted. Pass 2: depth `1`, time-to-drain `3600.0`.

   h. **Renamed record still counts one start (AC 4).** Pass 1: `tasks/old.md` unstarted with `task_identifier: 11111111-1111-4111-8111-111111111111`, plus `tasks/keep.md` unstarted with a different identifier, same pair. Pass 1: depth `2`, `math.Inf(1)`. Between passes delete `tasks/old.md` and add `tasks/new.md` with the same `task_identifier`, `status: in_progress`, same pair and `queued_at`, and `job_started_at` set. Pass 2: depth `1`, time-to-drain `3600.0` (matched by `task_identifier`).

   i. **Attribution to the previous-pass pair (AC 5).** Pass 1 board, all in `stage: prod`, all with `queued_at` set and no `job_started_at`:
      - `a.md`, `task_identifier` id-a, `assignee: github-update-go-agent` (unstarted).
      - `b.md`, id-b, `assignee: bborbe` (unstarted; stays unstarted in both passes).
      - `c.md`, id-c, `assignee: github-update-go-agent` (unstarted; stays unstarted in both passes — this keeps the original pair's series present in pass 2 so the finite assertion is not vacuous).
      Pass 1: depth `2` for `(prod, github-update-go-agent)`, depth `1` for `(prod, bborbe)`, both `+Inf`. Pass 2: rewrite `a.md` to `status: in_progress`, `stage: prod`, `assignee: bborbe`, `job_started_at` set, keeping id-a and `queued_at` (the result handler moved the assignee). Pass 2: `(prod, github-update-go-agent)` reads depth `1` and time-to-drain `3600.0` (the start is attributed to the pair the record was unstarted in); `(prod, bborbe)` reads depth `1` and time-to-drain `math.Inf(1)` (the start is not attributed to the new assignee, and `a.md` is not unstarted in pass 2). Do not assert on a pair with depth 0: `testutil.ToFloat64` on an absent series creates a zero series and the assertion would pass vacuously.

   j. **Window expiry (AC 6).** Use `v.nowFunc` for a controlled clock: `start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)`, `queuedAt := start.Add(-time.Hour)`, board with two unstarted records in one pair. Pass 1 at `start`: depth `2`, `math.Inf(1)`. Advance the clock one minute and rewrite one record with `job_started_at` set. Pass 2: depth `1`, `3600.0`. Advance the clock by another `3601 * time.Second` with the board unchanged. Pass 3: depth `1`, `math.Inf(1)` — the start is older than 3600 seconds and pruned.

   k. **A start is recorded at the pass clock, not at the field's value.** Pass 1: one unstarted record plus a second unstarted record in the same pair. Pass 2 at a controlled clock `T`: rewrite the first record with `job_started_at: "2099-01-01T00:00:00Z"` (a future value). Pass 2: depth `1`, time-to-drain `3600.0`. Advance the clock by `3601 * time.Second` with the board unchanged. Pass 3: `math.Inf(1)` — the recorded start time is the pass clock, so it expires on the normal schedule.

   l. **A failed listing records no start and leaves the previous-pass state untouched (Desired Behavior 4, Failure Modes row 1).** Run pass 1 (one unstarted record) and pass 2 (the same record with `job_started_at` set → one start, depth `1`, finite). Snapshot depth, time-to-drain, a copy of `v.unstartedPrevious`, and `len(v.unstartedStarts)`. Replace `v.ops.listFiles` with a function returning `nil, os.ErrPermission` and run pass 3: `ok` is false; depth and time-to-drain equal the snapshots; `v.unstartedPrevious` equals the snapshot (same keys and pairs); `len(v.unstartedStarts)` is unchanged.

   m. **Keep the two single-writer specs** (`never writes the three series from RunCycle`, `never writes the three series from Run with non-positive intervals`) with their bodies unchanged; only rename any wording in their titles/comments that mentions completions.

   Delete the old completion-based specs (they assert the old contract and would fail against the new one). Do not edit any other test file.

6. **Do not change anything else.** No change to `unstartedFromMap`, `queuedAtOf`, `jobStarted`, depth, oldest age, pair deletion, the failed-listing no-op, the vault label, the scan cycle, the task-age series, the open-task census, the stuck-planning gauge, the parked-probe gauge, the identifier index, the capped-idle sweep or the escalation paths. Do not touch `pkg/metrics/metrics.go`, `main.go`, any Makefile, any mock or any doc — those belong to prompt 2. Do not add a new ticker, listing, read, goroutine, timeout, configuration surface or lock.

7. **Self-check before finishing.** Re-run every command in `<verification>` and confirm each passes; walk AC 2–AC 6 and AC 10 against the change: the arithmetic spec reads 7200, the `+Inf` case reads `math.Inf(1)`, every start-definition clause has a spec, the previous-pair attribution spec passes, the window-expiry spec reads `math.Inf(1)` after the 3601-second jump, and the existing `pkg/scanner/unstarted_queue_internal_test.go`, `pkg/scanner/metrics_pass_internal_test.go` and `pkg/metrics/metrics_test.go` pass unchanged.

</requirements>

<constraints>

- **Frozen metric name, labels and type:** `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}`, a gauge. The dashboard query and the `AgentQueueStuck` alert expression in the nuke repo read it unchanged.
- **Frozen window:** the trailing window is a package constant of 3600 seconds. No environment variable, flag, chart value or other configuration surface sets it or disables the series.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent or empty. A change to the definition is a cross-repo change.
- **Frozen formula:** `+Inf` when depth > 0 and no start was observed in the trailing 3600 seconds; otherwise depth × 3600 ÷ starts. One series, one formula — do not keep the completion-based figure as a second series.
- **Single writer:** the three series are written only by the metrics pass (`recomputeVaultMetrics`). `scanFiles`, `RunCycle` and the start-up index build never write them.
- **No vault writes from the recompute.** It uses the existing listing and read operations only; no pull, no scan, no write, no commit.
- **Existing behaviour untouched:** the task-age series, the open-task census, the stuck-planning gauge, the scan cycle, the identifier index, the capped-idle sweep and the escalation paths are unchanged.
- **Starts live in memory only** and do not survive a restart; a pass whose listing fails neither records a start nor updates the previous-pass state.
- **No configuration knob** — no enable/disable flag, no window setting. `main.go` is untouched.
- **Single Go module; `make precommit` runs from the repo root.** The changed packages carry no Makefile.
- **The pass runs inline in `Run`'s goroutine** and the start state is single-goroutine: no locking is added.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
- Every new Go file carries the BSD license header used by the rest of the repo. No new file is expected here.

</constraints>

<verification>

Run from the repository root:

```bash
# the start-named symbols exist and the completion-named ones are gone
grep -n 'unstartedStartWindow\|pruneUnstartedStarts\|unstartedStart\|unstartedStarts\|unstartedPrevious' pkg/scanner/unstarted_queue.go pkg/scanner/metrics_pass.go pkg/scanner/vault_scanner.go
! grep -rnE 'unstartedCompletion|CompletionWindow|unstartedPreviousOpen|unstartedOpen' --include='*.go' pkg/scanner/

# no stale completion wording in the changed production files or the rewritten spec
! grep -rqi 'completion' pkg/scanner/unstarted_queue.go pkg/scanner/metrics_pass.go pkg/scanner/metrics_facts.go pkg/scanner/vault_scanner.go pkg/scanner/unstarted_time_to_drain_internal_test.go

# the scanner no longer reads facts.terminal
! grep -rn '\.terminal\b' --include='*.go' pkg/scanner/

# focused packages and the module build
go test -count=1 -mod=mod ./pkg/scanner/...
go test -count=1 -mod=mod ./pkg/metrics/...
go build -mod=mod ./...

# the rewritten specs actually ran (not skipped)
go test -count=1 -mod=mod ./pkg/scanner/ -v -args -ginkgo.v 2>&1 | grep -c 'unstarted time to drain'

# full gate
ROOTDIR=/workspace make precommit
```

Expected: the first grep prints the new symbols; every `! grep` absence check succeeds (no output); `go test` and `go build` exit 0; the `grep -c` prints a positive count (the `-v` flag is load-bearing — `go test` only prints the Ginkgo summary with `-v`); `ROOTDIR=/workspace make precommit` exits 0.

`make precommit` runs `ensure format generate test check addlicense` (Makefile.precommit). `generate` deletes and regenerates `mocks/`, so a stale fake fails the build. `check` also runs `vulncheck osv-scanner trivy`, which query external vulnerability databases; a failure there is a database or dependency finding, not evidence against this change — report it verbatim and do not edit `.trivyignore` or `VULNCHECK_IGNORE` to make it pass.

If `make precommit` exits non-zero, fix the failure, re-run only the failing target (`make lint`, `make test`, …), and report `"status":"failed"` unless the final `make precommit` exits 0.

</verification>
