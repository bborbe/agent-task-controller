---
status: completed
approved: "2027-01-01T16:16:19Z"
generating: "2027-01-01T16:21:45Z"
prompted: "2027-01-01T16:30:34Z"
verifying: "2027-01-01T16:47:40Z"
completed: "2027-01-01T16:47:47Z"
branch: dark-factory/start-rate-time-to-drain
task: e7b20da8-8a8c-507a-b074-b61e999fc152
---

## Summary

- `agent_controller_unstarted_time_to_drain_seconds` changes its divisor: depth × 3600 ÷ **starts** observed in the trailing 3600 seconds (was: completions), and `+Inf` when depth > 0 and no start was observed in the window.
- A **start** is a record that was unstarted in the previous successful metrics pass (open, `queued_at` set, no `job_started_at`) and carries a non-empty `job_started_at` in this pass; it is attributed to the `(stage, assignee)` pair the record was unstarted in.
- Starts replace completions in the in-memory trailing history: the same single metrics pass, the same 3600-second window, the same `+Inf` contract — only the observed transition changes (unstarted → started instead of open → terminal).
- The dashboard panel text and the stuck-queue alert text in the nuke repo say "completion"; their wording follows this change in the vault task's own nuke step. The alert expression is unchanged, and its meaning becomes "no start in the trailing hour" — the real stuck condition.
- Go change plus the design-doc contract and one `## Unreleased` changelog entry.

## Problem

The 2027-01-01 monthly update-go drain was measured against the deployed completion-rate formula and missed. At the fixed reading (the 05:34:22Z pass, the first gauge pass ≥ 60 min after the first completion) the estimate was `+Inf` because the trailing hour held zero completions, while the queue drained from 108 unstarted to 0 by the 11:44:23Z pass. The cause is structural: a task leaves the unstarted queue when its job **starts** (`job_started_at`), not when it completes — the depth falls as tasks start, while completions trail the starts by the job duration (minutes to hours). A completion-rate divisor reads `+Inf` through a burst drain, and it made `AgentQueueStuck` fire on the draining queue on 2027-01-01 (00:20:45Z–04:38:30Z) while the queue was actively starting tasks.

The operator ruling of 2027-01-01 (card `952a0064f49d98908d06d284a1f2d8cc`) changed the SC2 estimator to unstarted depth ÷ trailing 1 h start rate with a ±50% band. The backtest of that estimator on the same drain measured +36.6% at the fixed reading (the 01:04:22Z pass: depth 102, 7 starts in the trailing hour → 52,457 s; actual 38,401 s) — inside the ±50% band. This spec implements that estimator in the controller.

## Goal

After this work:

- A running controller publishes `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}` = depth × 3600 ÷ starts observed in the trailing 3600 seconds for the pair, `+Inf` when depth > 0 and no start was observed in the window.
- A start is a record unstarted in the previous successful metrics pass that carries a non-empty `job_started_at` in this pass, attributed to the pair it was unstarted in.
- The contract is written in the design doc's § Unstarted Queue Metrics, and the change is recorded under `## Unreleased` in the changelog.
- `make test` and `make precommit` are green, and every constructor call site compiles.

This spec delivers the instrument and its written contract only. The dashboard panel text, the alert rule text, the image pin bumps, the nuke/sun applies, the post-deploy stuck-half re-verification and the 2027-02-01 re-probe belong to the vault task's other steps.

## Non-goals

- **The Grafana dashboard panel text, the `AgentQueueStuck` alert rule text, the image pin bumps, the nuke/sun applies, the post-deploy stuck-half re-verification and the 2027-02-01 re-probe.** Those are the vault task's own steps.
- **Renaming the metric or changing its labels.** `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}` is frozen — the dashboard and the alert rules in the nuke repo read it.
- **Keeping the completion-based figure as a second series.** One series, one formula.
- **Persisting start history across a restart.** Starts are observed in memory from one pass to the next; a fresh process has none until it observes a transition.
- **Changing depth, oldest age, the unstarted definition, the 3600-second window, the 5-minute pass cadence, or the alert expression.**
- **Any configuration knob** — no enable/disable flag, no window setting.

## Acceptance Criteria

- [ ] `make test` exits 0 at the repo root — evidence: exit code. This is also the compile gate for every constructor call site.
- [ ] `agent_controller_unstarted_time_to_drain_seconds` is depth × 3600 ÷ starts observed in the trailing hour for the pair — evidence: a focused Ginkgo spec whose board holds 6 unstarted records in one pair, 2 of which were unstarted in the previous pass and carry a non-empty `job_started_at` in this pass, reads depth 4 and `agent_controller_unstarted_time_to_drain_seconds` = `7200`; exits 0.
- [ ] The value is `+Inf` when the pair has depth > 0 and no start was observed in the trailing hour — evidence: a focused Ginkgo spec reads `testutil.ToFloat64(...)` as `math.Inf(1)`; exits 0.
- [ ] A start is a record unstarted in the previous pass and carrying a non-empty `job_started_at` in this pass — evidence: a focused Ginkgo spec runs consecutive `recomputeVaultMetrics` passes over a board where one record is unstarted in pass 1 and has `job_started_at` set in pass 2: the first pass records no start (time-to-drain `+Inf` while depth > 0), the second pass counts one start (time-to-drain finite); a record terminal in both passes is not a start; a record unstarted in both passes is not a start; a record that moves to `hold` is not a start; a record that is unstarted in pass 1 and `status: completed` with `job_started_at` set in pass 2 counts one start; a record renamed between the two passes (same `task_identifier`, different path) still counts as one start; exits 0.
- [ ] The start is attributed to the pair the record was unstarted in, not the pair it carries when the start is observed — evidence: a focused Ginkgo spec with a record unstarted in `(stage=prod, assignee=github-update-go-agent)` in pass 1 whose pass-2 file has `job_started_at` set and `assignee: bborbe`: the pass-2 `agent_controller_unstarted_time_to_drain_seconds` is finite for `{stage="prod",assignee="github-update-go-agent"}` (it counts the start) and no start is counted for `{stage="prod",assignee="bborbe"}`; exits 0.
- [ ] A start older than the trailing hour falls out of the window: a start observed at a pass whose clock is more than 3600 seconds before the current pass's clock no longer counts, so time-to-drain returns to `+Inf` — evidence: a focused Ginkgo spec drives two passes with clocks 3601 seconds apart and reads `math.Inf(1)` after the second; exits 0.
- [ ] The `agent_controller_unstarted_time_to_drain_seconds` definition — its `Help:` line and the comment block above the var — states the start-rate divisor, not the completion-rate one — evidence: `grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go` returns the `Help:` line, and that output contains `starts in the trailing hour` and does not contain `completions` (case-insensitive); exits 0.
- [ ] `docs/controller-design.md` § Unstarted Queue Metrics carries the start-rate contract and no stale completion definition — evidence: `sed -n '/^## Unstarted Queue Metrics/,/^## /p' docs/controller-design.md` contains `starts`, `start rate`, `unstarted in the previous pass`, `job_started_at`, `3600 seconds`, `+Inf`, and `depth × 3600` (each `grep -cF` returns ≥ 1), and the same section body has `grep -ci 'completion'` = 0 (the `Completion.` paragraph is replaced by a `Start.` paragraph and the `Empty pairs` paragraph says no start is recorded); exits 0.
- [ ] The change is recorded under `## Unreleased` in `CHANGELOG.md` — evidence: `sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_time_to_drain_seconds'` returns ≥ 1 and the bullet names the start rate; exits 0.
- [ ] The existing unstarted-queue behaviour is unchanged — depth, oldest age, the unstarted definition, pair deletion, the failed-listing no-op, the vault label and the single-writer guarantees — evidence: the existing focused specs for those behaviours (`pkg/scanner/unstarted_queue_internal_test.go`, `pkg/scanner/unstarted_metrics_pass_internal_test.go`, `pkg/scanner/unstarted_publish_internal_test.go`, `pkg/scanner/unstarted_single_writer_internal_test.go`, `pkg/metrics/metrics_test.go` — the files present in the tree) pass unchanged under `make test`; exits 0.
- [ ] `make precommit` exits 0 — evidence: exit code. The target is `ensure format generate test check addlicense` (`Makefile.precommit:5`), so this AC covers `generate` (which deletes and regenerates `mocks/`, so a stale counterfeiter fake fails the build) and `test` (the full suite), plus format, lint, vet and the license header on any new file.

Scenario coverage: **NO new E2E scenario.** Every branch — the start transition, the previous-pair attribution, the `+Inf` cases, the window expiry, the pair deletion and the single-writer negatives — is reachable in-process through the scanner's pluggable file operations, a `Metrics` implementation backed by real gauges and `prometheus.DefaultGatherer`. No Docker, no cluster and no real git-rest are involved.

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

```bash
# full gate: compiles every call site, runs every spec
make test
make precommit

# focused packages
go test -count=1 ./pkg/scanner/...
go test -count=1 ./pkg/metrics/...

# frozen name and the start-rate definition in the metrics definition
grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go

# the written contract and the release record
grep -n '^## Unstarted Queue Metrics' docs/controller-design.md
sed -n '/^## Unstarted Queue Metrics/,/^## /p' docs/controller-design.md
grep -n '^## Unreleased' CHANGELOG.md
```

Expected: both make targets exit 0; both `go test` runs exit 0; the metric definition grep shows `starts in the trailing hour` and no `completions`; the design-doc section shows the start-rate contract and no `completion`; the CHANGELOG has the `## Unreleased` bullet.

## Desired Behavior

1. **Time to drain is depth ÷ trailing 1-hour start rate.** `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}` equals depth × 3600 ÷ the number of starts observed in the trailing 3600 seconds for the pair. When the count is 0 (including the first pass after a process start, when no previous pass exists), the value is `+Inf`. The metric name, labels and gauge type are frozen; the window is the package constant of 3600 seconds.

2. **A start is an unstarted → started transition observed across two passes.** A **start** is a record that was unstarted in the previous successful metrics pass (open — status neither completed, aborted nor hold — with `queued_at` present and non-empty and `job_started_at` absent, empty or whitespace-only) and carries a non-empty `job_started_at` in this pass. A record terminal in both passes is not a start; a record unstarted in both passes is not a start; a record that moves to `hold` is not a start; a record that is unstarted in the previous pass and terminal with `job_started_at` set in this pass is one start (the job started and finished between two passes). A record is matched across passes by its `task_identifier` frontmatter value when non-empty, falling back to its vault-relative path when it is empty.

3. **A start is attributed to the pair the record was unstarted in.** The recorded pair is the `(stage, assignee)` the record carried while it was unstarted (the previous pass's pair). A record that starts in `(prod, github-update-go-agent)` and whose assignee is changed by the result handler to `bborbe` before the next pass counts its start for `(prod, github-update-go-agent)` — the pool the start drains — and not for the new assignee. A record that was never observed unstarted (e.g. the first pass after a process start) counts no start.

4. **The trailing history is starts, in memory, pruned to the window.** The pass records each start with the pass clock and the pair; the trailing count for a pair is the number of its starts whose recorded time lies within 3600 seconds before the pass clock; starts older than the window are pruned on every successful pass. Starts live in memory only and do not survive a restart; a pass whose listing fails neither records a start nor updates the previous-pass state.

5. **Pair lifecycle, depth, oldest age, unstarted definition, deletion and single writer are unchanged.** A pair with at least one unstarted record has all three series `Set` on every successful pass; a pair that no longer has an unstarted record is deleted with `DeleteLabelValues` scoped to this controller's `vault` value; a failed listing writes nothing; all three series are published only from `recomputeVaultMetrics`; `scanFiles`, `RunCycle` and the start-up index build never write them. The recompute remains read-only.

6. **The contract and the change are written down.** `docs/controller-design.md` § Unstarted Queue Metrics states the start-rate formula, the start definition, the previous-pass pair attribution, the 3600-second window and the `+Inf` case, replacing the completion definition. `CHANGELOG.md` gains a `## Unreleased` bullet naming the series and the start-rate divisor.

## Suggested Decomposition

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | Scanner: replace the completion tracking with start tracking (unstarted → `job_started_at` set, attributed to the previous-pass pair), rename the window helpers, rewrite `pkg/scanner/unstarted_time_to_drain_internal_test.go` for the start-rate cases | DB1–DB4 | AC2–AC6 | — |
| 2 | Metric definition (`Help:` line and the comment block above `UnstartedTimeToDrainSeconds`), `docs/controller-design.md` § Unstarted Queue Metrics, `CHANGELOG.md` `## Unreleased` | DB6 | AC7–AC9 | — |
| 3 | Full gate: `make test` + `make precommit`, and the unchanged-behaviour regression specs | DB5 | AC1, AC10, AC11 | 1, 2 |

## Constraints

- **Frozen metric name, labels and type:** `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}`, a gauge. The dashboard query and the `AgentQueueStuck` alert expression in the nuke repo read it unchanged.
- **Frozen window:** the trailing window is a package constant of 3600 seconds. No environment variable, flag, chart value or other configuration surface sets it or disables the series.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent or empty. A change to the definition is a cross-repo change.
- **The contract lives in the design doc.** `docs/controller-design.md` § Unstarted Queue Metrics is the cross-repo contract the nuke repo consumes; a change to the meaning of the value (completions → starts) updates that section in the same change.
- **Single writer:** the series are written only by the metrics pass.
- **No vault writes from the recompute.** It uses the existing listing and read operations only.
- **Existing behaviour untouched:** the task-age series, the open-task census, the stuck-planning gauge, the scan cycle, the identifier index, the capped-idle sweep and the escalation paths are unchanged.
- **Single Go module; `make precommit` runs from the repo root.** The changed packages carry no Makefile.
- **The pass runs inline in `Run`'s goroutine** and the start state is single-goroutine: no locking is added.

## Assumptions

- `job_started_at` is stamped on the task file by the executor when the job is created and is not cleared afterwards, so a record that was unstarted in the previous pass and carries it in this pass started in the interval.
- The metrics pass cadence is 5 minutes (`metricsInterval` in `main.go`), so a start is observed at the first pass after `job_started_at` lands; the recorded time carries that pass's clock, which is what the trailing-hour window measures. A start observed at the pass clock is within the hour of the actual start.
- The task directory listing returns every `.md` file in that directory — the same listing the scan cycle and the index build already rely on.
- The set of distinct `(stage, assignee)` pairs is small, so the series cardinality stays bounded.
- `testutil.ToFloat64` from the Prometheus client library is available for value assertions (already a direct module dependency).

## Failure Modes

| Trigger | Expected behavior | Recovery | Detection | Reversibility | Concurrency |
|---|---|---|---|---|---|
| The directory listing fails (git-rest error, vault unavailable) | The pass writes nothing: previously published values stay, no start is recorded, and the previous-pass state is not updated | The next pass (5 min later) recomputes from the last good state and logs `metrics recompute: list ... failed` for the failed one | The warning line naming the failed listing; frozen values across scrapes | Reversible | The pass runs inline in `Run`'s goroutine |
| The vault API rate-limits or times out a listing/read | Same as a failed listing for a failed listing; a failed per-file read skips that file only | The next pass retries; a skipped file is not stamped and is re-read next pass | The warning line; pair counts sum to fewer than the board's unstarted records | Reversible | The pass runs inline in `Run`'s goroutine |
| One file cannot be read or parsed | That file is skipped: it lands in no pair and never affects depth, age or starts | Automatic on the next successful read (a skip is not cached) | Pair counts sum to fewer than the unstarted records on the board | Reversible | N/A |
| The process restarts | Start history is empty: a pair with depth > 0 and no observed start reads `+Inf` until a start is observed | Starts accumulate from the first observed transition | `+Inf` on a draining queue right after a pod restart | Reversible | N/A |
| A record starts and its job ends (assignee changed) between two passes | The start is counted for the pair the record was unstarted in (previous pass), so the drain is attributed to the pool it drained | None needed | Time-to-drain finite for the draining pool right after the start | Reversible | N/A |
| A record starts and completes between two passes | `job_started_at` is present in this pass and the record was unstarted in the previous pass: one start is counted | None needed | Time-to-drain finite for the pair | Reversible | N/A |
| A record is aborted or moved to `hold` without starting | Not a start: `job_started_at` is absent; the record leaves the depth and the start count is unaffected | None needed | Depth dropping without a start | Reversible | N/A |
| A start older than the trailing hour | Pruned on the next pass: the trailing count falls and time-to-drain returns to `+Inf` on the first pass whose clock is > 3600 s after the start | Automatic on the next tick | Time-to-drain rising to `+Inf` as the queue stalls | Reversible | N/A |
| Start history grows without bound | Starts older than the 3600-second window are pruned on every successful pass, so the in-memory history holds at most the starts of the trailing hour | None needed — pruning is automatic | Memory profile or history length | Reversible | N/A |
| A record's `job_started_at` lies in the future (clock skew, hand-edited frontmatter) | The start is recorded at the pass clock, not at the field's value; the window is measured from the pass clock | Corrects when the clock settles | A start counted at the pass after the field landed | Reversible | N/A |
| Process clock jumps backwards | Start timestamps in the future stay in the window until the clock catches up | Corrects after the clock settles | A time-to-drain that stays finite across a stall | Reversible | N/A |
| A record turns terminal and back to non-terminal between two passes | The net transition across the pass boundary is what counts; a record unstarted in both passes is not a start | None needed | A start count lower than the number of `job_started_at` appearances | Reversible | N/A |
| The full read takes longer than the metrics interval | The ticker drops the missed ticks; the next pass starts when the previous returns | The interval effectively becomes the read duration | The value's apparent cadence versus the fixed interval | Reversible | Ticks are dropped, not queued |
| Two consecutive passes straddle a start | The second pass records the start at its clock; the trailing count rises and time-to-drain falls | Automatic on the next tick | Time-to-drain dropping as the queue drains | Reversible | N/A |

## Security / Abuse Cases

- **What can an attacker control?** Task frontmatter — `status`, `queued_at`, `job_started_at`, `stage`, `assignee` — because agents and operators write those files. Every value is parsed defensively: a non-string or empty `job_started_at` means no start, and no frontmatter value becomes a label beyond `stage` and `assignee`, whose distinct values are bounded by the vault's own task files. No file content reaches a log line.
- **What crosses a trust boundary?** Nothing new. The pass is a read-only consumer of files the scanner already reads; it adds no HTTP endpoint, no Kafka message, no write path and no new credential.
- **What can hang or retry forever?** Nothing new: the pass is a bounded loop over one listing with a context check per file and performs no retries.

## Do-Nothing Option

The deployed controller keeps publishing depth × 3600 ÷ completions, which reads `+Inf` through every burst drain (the 2027-01-01 drain was `+Inf` at its fixed reading for 3 hours) and makes `AgentQueueStuck` fire on a draining queue. SC2 of the task and the goal stays unmet, the operator's 2027-01-01 ruling (start-rate estimator, ±50% band) is not implemented, and the 2027-02-01 drain cannot be re-probed against the agreed estimator.
