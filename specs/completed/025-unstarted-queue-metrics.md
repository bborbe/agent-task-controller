---
status: completed
approved: "2026-12-29T00:46:00Z"
generating: "2026-12-29T00:51:55Z"
prompted: "2026-12-29T01:30:42Z"
verifying: "2026-12-29T01:44:01Z"
completed: "2026-12-29T02:06:51Z"
branch: dark-factory/unstarted-queue-metrics
task: 04bd733b-cf19-5634-bd5d-88547f460074
---

## Summary

- Three new Prometheus gauge series report, per controller vault and per stage pool and assignee, how many agent task records are waiting unstarted, how long the oldest has waited, and how long the queue will take to drain at the trailing 1-hour completion rate.
- `agent_controller_unstarted_tasks{vault,stage,assignee}` is the depth; `agent_controller_unstarted_oldest_age_seconds{vault,stage,assignee}` is the age in seconds of the oldest unstarted record; `agent_controller_unstarted_time_to_drain_seconds{vault,stage,assignee}` is depth ÷ trailing 1-hour completion rate.
- **Unstarted** is an open record (`status` neither `completed`, `aborted` nor `hold` — the same open set the task-age and census instruments use) whose `queued_at` is set and which has no Job started (`job_started_at` absent or empty). The `stage` label carries the record's `stage` frontmatter value (the stage pool: `dev` or `prod`); the `assignee` label carries its `assignee` value.
- All three series ride the existing single metrics pass (`recomputeVaultMetrics`) and its 5-minute ticker — no new ticker, no new listing, no new read. A **completion** is a record observed open in the previous pass and terminal (`completed` or `aborted`) in this pass; completions are kept in memory and do not survive a restart.
- Go change plus the metric contract written into `docs/controller-design.md` and one `## Unreleased` `CHANGELOG.md` bullet. The dashboard, the alert rules, the image pin bump and the nuke/sun applies stay the task's own subtasks.

## Problem

The agent queue has no per-pool, per-assignee view. `agent_controller_open_tasks{vault,phase,task_type}` counts open records by phase and task type — not by assignee, and not restricted to records that have not started. `agent_controller_task_oldest_age_seconds{vault}` covers every non-terminal record in the vault, not the unstarted queue per stage pool. Nothing reports how many agent tasks are waiting unstarted per stage pool and assignee, how long the oldest has waited, or how long the queue will take to drain; those numbers are read by hand today. The goal [[Every Agent Stage Pool Reports Its Queue Depth, Age and Time to Drain]] SC1 and SC2 rest on exactly those three numbers.

## Goal

After this work:

- A running controller publishes `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds` and `agent_controller_unstarted_time_to_drain_seconds`, each labelled `vault`, `stage`, `assignee`, from the existing 5-minute metrics pass.
- Each `(stage, assignee)` pair with at least one unstarted record publishes all three values; a pair that no longer has an unstarted record is deleted from the exposition.
- `agent_controller_unstarted_tasks` equals the number of unstarted records in the pair.
- `agent_controller_unstarted_oldest_age_seconds` equals the age in seconds of the oldest unstarted record in the pair (0 when none of its unstarted records carries a parseable `queued_at`).
- `agent_controller_unstarted_time_to_drain_seconds` equals depth ÷ trailing 1-hour completion rate, and `+Inf` when depth > 0 and no completion was observed in the trailing hour.
- The contract is written in `docs/controller-design.md`, and the change is recorded under `## Unreleased` in `CHANGELOG.md`.
- `make test` and `make precommit` are green, and every constructor call site compiles.

This spec delivers the instrument and its written contract only. The dashboard panel, the alert rules, the image pin bumps and the dev/prod/sun applies belong to the task's other subtasks, and the spec carries no Post-Deploy acceptance criterion.

## Non-goals

- **The Grafana dashboard, the Alertmanager rules, the image pin bumps, the nuke/sun applies and the e2e verification.** Those are the task's other subtasks.
- **Changing the existing task-age or open-task-census instruments.** Their names, labels, definitions and cadence are unchanged.
- **A per-record series.** One series per task over tens of thousands of files is a cardinality bomb; the `(vault, stage, assignee)` aggregate is the design.
- **A new ticker, a new listing, a new read, or a change to the 5-minute cadence.** The existing metrics pass already lists and parses every task file.
- **Persisting completion history across a restart.** Completions are observed in memory from one pass to the next; a fresh process has none until it observes a transition.
- **A filter by phase or task_type, or a normalisation of the label values.** The label values are the record's own frontmatter values, passed through verbatim.
- **Any configuration knob** — no enable/disable flag, no window setting, no per-vault allowlist: the window is a package constant of 3600 seconds.
- **Changing the phase model, the terminal status set, or any existing record's status.** No record is closed or backfilled here.
- **A release tag.** `CHANGELOG.md` `## Unreleased` is in scope; cutting the tag is not.

## Acceptance Criteria

- [ ] `make test` exits 0 at the repo root — evidence: exit code. This is also the compile gate for every constructor call site.
- [ ] All three series are declared with the frozen names and label sets — `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds`, `agent_controller_unstarted_time_to_drain_seconds`, each labelled exactly `vault`, `stage`, `assignee`, each a gauge family — evidence: a `pkg/metrics` spec Sets each series through the default implementation, gathers `prometheus.DefaultGatherer`, and asserts for each family that it is present, that its label names are exactly `[vault, stage, assignee]`, and that `mf.GetType() == dto.MetricType_GAUGE`; `go test -count=1 ./pkg/metrics/...` exits 0.
- [ ] The doc comment above each metric definition states that the series is a level rather than a counter — evidence: for each of the three names, `grep -B25 'Name: "<name>"' pkg/metrics/metrics.go | grep -c 'level'` returns ≥1, and `grep -B25 'Name: "agent_controller_unstarted_tasks"' pkg/metrics/metrics.go | grep -c 'queued_at'` returns ≥1.
- [ ] Unstarted is: open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, and `job_started_at` absent, empty or whitespace-only. A record with `status: in_progress`, `queued_at` set and no `job_started_at` is counted; one with `job_started_at` set is not; one with no `queued_at` is not; one with `status: completed`, `status: aborted` or `status: hold` is not; one with `job_started_at: ""` or `job_started_at: " "` is counted — evidence: focused Ginkgo run exits 0, reading the three gauges through `testutil.ToFloat64` on a fixed board.
- [ ] Depth is counted per `(stage, assignee)` pair — evidence: a focused Ginkgo spec over a board holding two unstarted records with `stage: prod`, `assignee: github-update-go-agent`, one with `stage: dev`, `assignee: sentry-analyzer-agent`, and one with `stage: prod`, `assignee: sentry-analyzer-agent` reads `agent_controller_unstarted_tasks{vault="<vault>",stage="prod",assignee="github-update-go-agent"} == 2`, `{stage="dev",assignee="sentry-analyzer-agent"} == 1` and `{stage="prod",assignee="sentry-analyzer-agent"} == 1`; exits 0.
- [ ] The `stage` and `assignee` label values are the record's own frontmatter values passed through verbatim; a missing or non-string value is published as the empty label value and the record is still counted (no normalisation, no sentinel, no filtering) — evidence: a focused Ginkgo spec with one unstarted record carrying no `stage` and no `assignee` reads the pair `{stage="",assignee=""}` with depth 1; exits 0.
- [ ] The oldest age is the age in seconds of the oldest unstarted record in the pair, measured from its `queued_at` to the pass clock, truncated to whole seconds and clamped at 0 when `queued_at` lies in the future — evidence: a focused Ginkgo spec with one unstarted record whose `queued_at` is two hours before the pass clock reads `agent_controller_unstarted_oldest_age_seconds` as `7200` (within a 2-second tolerance for the test's own clock read), a second record with an older `queued_at` raises the value to the older age (maximum, not sum or average), a record whose `queued_at` is one hour in the future reads `0`, and a record whose `queued_at` is a date-only `YYYY-MM-DD` value parses as midnight UTC and yields the age from that instant; exits 0.
- [ ] A record whose `queued_at` is present but unparseable counts toward depth and contributes nothing to the age: a pair whose only unstarted record has an unparseable `queued_at` reads depth 1 and oldest age 0 — evidence: focused Ginkgo run exits 0.
- [ ] `agent_controller_unstarted_time_to_drain_seconds` is depth × 3600 ÷ completions observed in the trailing hour for the pair — evidence: a focused Ginkgo spec whose board holds a pair with depth 4 and whose previous-to-current pass observation saw 2 completions for that pair reads `7200`; exits 0.
- [ ] A completion is a record that was open in the previous pass and terminal (`completed` or `aborted`) in this pass; a record terminal in both passes is not a completion, a record open in both passes is not a completion, a record that moves to `hold` is not a completion, and the first pass after start records no completions — evidence: a focused Ginkgo spec runs two consecutive `recomputeVaultMetrics` passes over a board where one record transitions to `completed` and one stays `in_progress`: after the first pass no completion is counted (time-to-drain is `+Inf` while depth > 0), after the second pass the completion is counted and time-to-drain is finite; a board whose records were already terminal before the first pass records no completion; a record moved to `hold` leaves the pair without recording a completion; a record renamed between the two passes (same `task_identifier`, different path) still counts as one completion; exits 0.
- [ ] `agent_controller_unstarted_time_to_drain_seconds` is `+Inf` when the pair has depth > 0 and no completion was observed in the trailing hour — evidence: a focused Ginkgo spec reads `testutil.ToFloat64(...)` as `math.Inf(1)`; exits 0.
- [ ] A completion older than the trailing hour falls out of the window: a completion observed at a pass whose clock is more than 3600 seconds before the current pass's clock no longer counts, so time-to-drain returns to `+Inf` — evidence: a focused Ginkgo spec drives two passes with clocks 3601 seconds apart and reads `math.Inf(1)` after the second; exits 0.
- [ ] A pair that no longer has an unstarted record is deleted from the exposition rather than left at 0, and the deletion is scoped to the controller's own `vault` value so another vault's series is untouched — evidence: a focused Ginkgo spec seeds the pair through a first pass, rewrites the record to `completed`, runs a second pass and gathers `prometheus.DefaultGatherer`, asserting no sample exists for that `(vault, stage, assignee)`; a sample seeded under a different `vault` value survives; exits 0.
- [ ] A failed listing writes nothing: the values from the previous successful pass stay in place, and no completion is recorded — evidence: a focused Ginkgo spec seeds values through one successful pass, then runs a pass whose `listFiles` returns an error and asserts the gathered values are unchanged; exits 0.
- [ ] The `vault` label carries the constructor's `vaultName` verbatim: a scanner constructed with `vaultName = "openclaw"` publishes under `vault="openclaw"`, and no display name or slug mapping is applied — evidence: focused Ginkgo spec reading the series by that label combination; exits 0.
- [ ] The three series are written only by the metrics pass, never by `scanFiles`, `RunCycle` or the start-up index build — evidence: a focused Ginkgo spec seeds a sentinel into each of the three series, runs `RunCycle` over a board holding an unstarted record, and reads the sentinels back unchanged; a second spec runs `Run` with `pollInterval = 0` and a non-positive `metricsInterval` over that board and reads the sentinels unchanged after `Run` returns; exits 0. Supporting negative evidence: `grep -nE 'agent_controller_unstarted_tasks|agent_controller_unstarted_oldest_age_seconds|agent_controller_unstarted_time_to_drain_seconds' pkg/scanner/*.go` returns 0 lines — the scanner writes through the metrics accessors, never by name.
- [ ] `docs/controller-design.md` carries the contract — evidence: `grep -n '^## Unstarted Queue Metrics' docs/controller-design.md` returns ≥1, and the section body, extracted from that heading to the next `## `, contains all three metric names, the three label names (`vault`, `stage`, `assignee`), the fields `queued_at` and `job_started_at`, the words `level`, `single writer` and `+Inf`, the window `3600 seconds`, and the statement that a completion is a record non-terminal in the previous pass and terminal in this pass; each `grep -cF` for a fixed string and each plain `grep -c` for a word returns ≥1.
- [ ] The change is recorded under `## Unreleased` in `CHANGELOG.md` — evidence: `grep -n '^## Unreleased' CHANGELOG.md` returns ≥1, and `sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_tasks'` returns ≥1, with the same probe for `agent_controller_unstarted_time_to_drain_seconds` returning ≥1.
- [ ] `make precommit` exits 0 — evidence: exit code. The target is `ensure format generate test check addlicense` (`Makefile.precommit:5`), so this AC covers `generate` (which deletes and regenerates `mocks/`, so a stale counterfeiter fake fails the build) and `test` (the full suite), plus format, lint, vet and the license header on any new file.

Scenario coverage: **NO new E2E scenario.** Every branch — the unstarted classification, the per-pair depth, the verbatim labels, the age maximum and clamp, the unparseable `queued_at`, the time-to-drain arithmetic, the transition-based completion, the `+Inf` cases, the window expiry, the pair deletion, the failed listing, the vault label and the single-writer negatives — is reachable in-process through the scanner's pluggable file operations, a `Metrics` implementation backed by real gauges and `prometheus.DefaultGatherer`. No Docker, no cluster and no real git-rest are involved.

## Verification

```bash
# full gate: compiles every call site, runs every spec
make test
make precommit

# focused packages
go test -count=1 ./pkg/scanner/...
go test -count=1 ./pkg/metrics/...

# frozen names and labels in the metrics definitions
grep -n 'agent_controller_unstarted_tasks' pkg/metrics/metrics.go
grep -n 'agent_controller_unstarted_oldest_age_seconds' pkg/metrics/metrics.go
grep -n 'agent_controller_unstarted_time_to_drain_seconds' pkg/metrics/metrics.go

# the scanner writes through the accessors, never by metric name
grep -nE 'agent_controller_unstarted_tasks|agent_controller_unstarted_oldest_age_seconds|agent_controller_unstarted_time_to_drain_seconds' pkg/scanner/*.go   # expect no output

# the written contract and the release record
grep -n '^## Unstarted Queue Metrics' docs/controller-design.md
grep -n '^## Unreleased' CHANGELOG.md
```

Expected: both make targets exit 0; both `go test` runs exit 0; each grep prints at least one line except the scanner grep, which prints nothing.

## Desired Behavior

1. **Three level gauges, with frozen names and labels.** `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds` and `agent_controller_unstarted_time_to_drain_seconds` are gauge vectors labelled `vault`, `stage`, `assignee`. They are exposed through the metrics interface, implemented by the default implementation and by the regenerated fake, and each doc comment states that the value is a level rather than a counter — it is recomputed on every metrics pass and falls back to nothing when the condition clears. The accessor method names and their parameter order are the implementer's choice at impl time; the metric names, the label names and the returned gauge type are frozen.

2. **Unstarted is open, with `queued_at` set and no Job started.** A record is unstarted when its `status` is neither `completed`, `aborted` nor `hold` — the same open set the task-age and census instruments use, so a held record is not counted (an empty or unknown status is open) — its `queued_at` field is present and non-empty, and its `job_started_at` field is absent, empty or whitespace-only. A record failing any clause is not counted in any of the three series. The `stage` and `assignee` label values are the record's own frontmatter values passed through verbatim; a missing or non-string value is the empty label value and the record is still counted — no normalisation, no sentinel and no filtering. Frontmatter is deduplicated through the existing frontmatter helper and unmarshalled once per pass; a file that cannot be read, has no frontmatter, or will not deduplicate or unmarshal is skipped silently and counted in no pair.

3. **Depth is the count of unstarted records per `(stage, assignee)` pair.** A pair is published with `agent_controller_unstarted_tasks` equal to the number of unstarted records carrying that `(stage, assignee)` combination in the pass's listing.

4. **The oldest age is the maximum age in the pair, measured from `queued_at`.** For each unstarted record the age is the pass clock minus its `queued_at`, truncated to whole seconds and clamped to 0 when `queued_at` lies in the future. `agent_controller_unstarted_oldest_age_seconds` is the maximum of those ages over the pair's unstarted records. A record whose `queued_at` is present but does not parse as RFC3339 or a date-only `YYYY-MM-DD` (the latter read as midnight UTC) contributes to the depth but to no age; a pair whose unstarted records all have unparseable `queued_at` publishes an oldest age of 0. One clock read is taken per pass and used for every record in that pass.

5. **Time to drain is depth ÷ trailing 1-hour completion rate.** A **completion** is a record that was open in the previous successful metrics pass and is terminal (`completed` or `aborted`) in this pass; a record that was on `hold` in the previous pass and is terminal in this pass is not a completion, because `hold` is not open. A record is matched across passes by its `task_identifier` frontmatter value when non-empty, falling back to its vault-relative path when it is empty. The pass records each completion with the pass clock and the record's `(stage, assignee)`. The trailing count for a pair is the number of its completions whose recorded time lies within 3600 seconds before the pass clock; the trailing rate per second is that count ÷ 3600. `agent_controller_unstarted_time_to_drain_seconds` equals depth ÷ rate, i.e. depth × 3600 ÷ count. When the count is 0 (including the first pass after a process start, when no previous pass exists), the value is `+Inf`. Completions live in memory only and do not survive a restart; a pass whose listing fails neither records a completion nor updates the previous-pass state.

6. **Pair lifecycle matches the open-task census.** A pair with at least one unstarted record has all three series `Set` on every successful pass. A pair that no longer has an unstarted record is deleted from the exposition with `DeleteLabelValues` scoped to the controller's own `vault` value — never left at 0 and never a blanket `Reset`, so a second controller's series is untouched. A failed listing writes nothing: the previous pass's values stay, and on a pod's first failed pass no series exists yet.

7. **Single writer, existing pass, existing ticker.** All three series are published from the existing metrics pass (`recomputeVaultMetrics`) that the existing 5-minute metrics ticker already drives — no new ticker, no second listing and no second read of any task file. `scanFiles`, `RunCycle` and the start-up index build never write these series. The recompute remains read-only: no pull, no scan, no vault write.

8. **The contract is written down and the change is recorded.** `docs/controller-design.md` gains a `## Unstarted Queue Metrics` section, in the same form as the existing `## Task Age Metrics` and `## Open Task Census` sections, stating the three series, their label sets, the unstarted definition (the same open set the two sibling sections use), the age semantics, the time-to-drain formula and its 3600-second trailing window, the `+Inf` case and the pair-deletion rule — that section is the contract the dashboard and alert rules in `bborbe/nuke` consume. `CHANGELOG.md` gains a `## Unreleased` entry naming the series.

## Constraints

- **Frozen metric names:** `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds`, `agent_controller_unstarted_time_to_drain_seconds`. They are read by a dashboard query and alert rules that live in `bborbe/nuke`; a rename breaks them silently.
- **Frozen label names and sources:** labels `vault`, `stage`, `assignee`. `vault` is the scanner's configured `VAULT_NAME` verbatim; `stage` and `assignee` are the record's own frontmatter values verbatim. No record identifier, path or filename ever becomes a label value.
- **Frozen window:** the trailing completion window is a package constant of 3600 seconds. No environment variable, flag, chart value or other configuration surface sets it or disables the series.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent or empty. A change to the definition is a cross-repo change.
- **The contract lives in the design doc.** `docs/controller-design.md` § Unstarted Queue Metrics is the cross-repo contract `bborbe/nuke` consumes; a change to any of the names, labels, definitions or the window needs its own spec that updates that section in the same change.
- **Single writer:** the series are written only by the metrics pass. `scanFiles` must not also `Set` them — two writers would make the value depend on which path ran last.
- **No vault writes from the recompute.** It uses the existing listing and read operations only.
- **Existing behaviour untouched:** the task-age series, the open-task census, the stuck-planning gauge, the scan cycle, the identifier index, the capped-idle sweep and the escalation paths are unchanged.
- **Single Go module; `make precommit` runs from the repo root.** The changed packages carry no Makefile.
- **The pass runs inline in `Run`'s goroutine** and the completion state is single-goroutine: no locking is added.

## Assumptions

- A deployed controller sets `VAULT_NAME` (required today), so the `vault` label always has a value.
- `stage` and `assignee` values come from the vault's task files; the set of distinct values is small (the stage pools are `dev` and `prod`; assignees are the agent names), so the series cardinality stays bounded.
- The task directory listing returns every `.md` file in that directory — the same listing the scan cycle and the index build already rely on.
- The metrics pass cadence is 5 minutes (`metricsInterval` in `main.go`), so a completion is observed at the first pass after the record turned terminal; the recorded time carries that pass's clock, which is what the trailing-hour window measures.
- `testutil.ToFloat64` from the Prometheus client library is available for value assertions (already a direct module dependency).

## Failure Modes

| Trigger | Expected behavior | Recovery | Detection | Reversibility | Concurrency |
|---|---|---|---|---|---|
| The directory listing fails (git-rest error, vault unavailable) | The pass writes nothing: previously published values stay, no completion is recorded, and the previous-pass state is not updated | The next tick recomputes from the last good state | The warning line naming the failed listing; frozen values across scrapes | Reversible | The pass runs inline in `Run`'s goroutine |
| One file cannot be read or parsed | That file is skipped: it lands in no pair and never affects depth, age or completions | Automatic on the next successful read | Pair counts sum to fewer than the unstarted records on the board | Reversible | N/A |
| A record's `queued_at` is present but unparseable | The record counts in the depth; it contributes nothing to the age, and a pair with only unparseable records reads age 0 | Corrects when the field is fixed | A non-zero depth with a zero oldest age | Reversible | N/A |
| A record's `queued_at` lies in the future (clock skew, hand-edited frontmatter) | The age clamps to 0; no negative value is published | Corrects when the clock catches up or the field is fixed | A record visibly absent from the expected age | Reversible | N/A |
| An operator or the capped-idle sweep moves a record to `hold` | The record leaves the unstarted set (the same open set the age and census instruments use): depth drops, it contributes no age, and its transition is not a completion | None needed — the park is deliberate | Depth dropping without a completion | Reversible | N/A |
| A record carries a non-string `stage` or `assignee` | The value is published as the empty label value and the record is still counted (no normalisation, no sentinel, no filtering) | Corrects when the frontmatter is fixed | A `{stage="",assignee=""}` pair carrying the count | Reversible | N/A |
| Completion history grows without bound | Completions older than the 3600-second window are pruned on every pass, so the in-memory history holds at most the transitions of the trailing hour | None needed — pruning is automatic | Memory profile or history length | Reversible | N/A |
| The process restarts | Completion history is empty: a pair with depth > 0 and no observed completion reads `+Inf` until a transition is observed | Completions accumulate from the first observed transition | `+Inf` on a draining queue right after a pod restart | Reversible | N/A |
| A record turns terminal and back to non-terminal between two passes | The net transition across the pass boundary is what counts; a record non-terminal in both passes is not a completion | None needed | A completion count lower than the number of terminal transitions | Reversible | N/A |
| The full read takes longer than the metrics interval | The ticker drops the missed ticks; the next pass starts when the previous returns | The interval effectively becomes the read duration | The value's apparent cadence versus the fixed interval | Reversible | Ticks are dropped, not queued |
| Two consecutive passes straddle a record turning terminal | The second pass records the completion at its clock; the trailing count rises and time-to-drain falls | Automatic on the next tick | Time-to-drain dropping as the queue drains | Reversible | N/A |
| Process clock jumps backwards | Ages clamp to 0; completion timestamps in the future stay in the window until the clock catches up | Corrects after the clock settles | A sudden drop in the oldest age | Reversible | N/A |

## Security / Abuse Cases

- **What can an attacker control?** Task frontmatter — `status`, `queued_at`, `job_started_at`, `stage`, `assignee` — because agents and operators write those files. Every value is parsed defensively: an unparseable timestamp contributes no age and a future timestamp clamps to 0. No file content reaches a log line, and no frontmatter value becomes a label beyond `stage` and `assignee`, whose distinct values are bounded by the vault's own task files.
- **What crosses a trust boundary?** Nothing new. The pass is a read-only consumer of files the scanner already reads; it adds no HTTP endpoint, no Kafka message, no write path and no new credential.
- **What can hang or retry forever?** Nothing new: the pass is a bounded loop over one listing with a context check per file and performs no retries.
- **What is the label cardinality?** Bounded by the distinct `(stage, assignee)` pairs present in the vault — the stage pools are two values and assignees are the agent names; record identity is deliberately absent.
- **What must be validated?** `queued_at` must parse before it is used for an age; `stage` and `assignee` come from parsed frontmatter, never from a file path; the window is a constant and never read from configuration.

## Suggested Decomposition

**Size acknowledged:** 8 Desired Behaviors × 19 Acceptance Criteria across 4 code layers — the metrics surface, the unstarted classifier and age, the time-to-drain completion tracking, and the docs — stays one spec because the three series share one classifier, one pass and one pair lifecycle; splitting would duplicate the frozen label and definition contracts across two specs.

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | The metrics surface: the three gauge vectors with their frozen names, labels and doc comments, the three interface accessors, the default implementations, the regenerated fake, and a `pkg/metrics` spec that gathers the registry and asserts the three families, their gauge type and their exact label names | 1 | 2, 3 | — |
| 2 | The unstarted classifier, depth and age: the unstarted predicate, the per-`(stage, assignee)` counting, the verbatim labels, the oldest-age maximum with the `queued_at` parse and clamp, the pair publish/delete lifecycle, the failed-listing no-write rule, plus the unit specs for the classification, the per-pair depth, the labels, the age and the pair deletion | 2, 3, 4, 6 | 4-8, 13, 14, 15 | prompt 1 (the pass writes through the accessors) |
| 3 | The time-to-drain instrument: the cross-pass completion observation, the 3600-second trailing window, the depth × 3600 ÷ count arithmetic, the `+Inf` cases and the restart behaviour, plus the unit specs for the transition completion, the window expiry, the `+Inf` values and the single-writer negatives | 5, 7 | 9, 10, 11, 12, 16 | prompt 2 (the pass and the pair set it publishes) |
| 4 | The record: the `## Unstarted Queue Metrics` contract section in `docs/controller-design.md` and the `## Unreleased` `CHANGELOG.md` entry | 8 | 17, 18 | prompts 1-3 (the contract text names what they built) |

The DB column numbers the Desired Behavior entries; AC1 (`make test`) and AC19 (`make precommit`) are whole-repo gates satisfied once all four prompts have landed. Rationale: prompt 1 creates the series the rest writes through; prompt 2 adds the classifier and the pair lifecycle to the existing pass; prompt 3 adds the completion state and the arithmetic on top of it; prompt 4 writes the contract and the release record and touches no code. The dashboard, the alert rules and the deploy are the task's own subtasks, not this spec's.

## Do-Nothing Option

Not acceptable. The goal's SC1 and SC2 are statements about queue depth, age and time to drain per stage pool, and today none of those numbers exists as an instrument: depth per assignee is a hand count, and the oldest record in the vault (`agent_controller_task_oldest_age_seconds`) is a different population from the unstarted queue. The change rides the pass that already lists and parses every task file, so its cost is one classifier and one in-memory counter on a path that already runs every five minutes. The dashboard, the alert rules and the drain probe that build on these series cannot start without them.
