---
status: completed
spec: [024-task-file-lock]
summary: Implemented the pre-effect task-file lock check with the own-job rule, bounded 60-minute retry loop, LOCK_ENABLED wiring, lock-check metrics, tests, design doc update, and changelog entry.
execution_id: 4e5a0b13-d062-5e53-ae80-34ad74e5c9aa-exec-058-spec-024-pre-effect-check-and-retry
dark-factory-version: dev
created: "2026-12-24T00:20:00Z"
queued: "2026-12-24T08:43:54Z"
started: "2026-12-24T09:18:10Z"
completed: "2026-12-24T09:30:27Z"
---

# Check the lock before the planning-retry escalation and retry it for an hour

<summary>
- Before the planning-retry escalation writes its fields or posts its comment, the controller checks the task's lock through vault-api.
- A lock held by the very job that delivered the failed result does not suppress the escalation; another job's lock or a failed check does.
- A suppressed escalation retries itself on the periodic cycle for 60 minutes with growing distance, then gives up; the first clear answer decides.
- Two metrics count each check outcome and each retry pass, and the design doc and changelog record the new rule.
- The check is off by default; with the default configuration nothing changes.

</summary>

<objective>
Implement the pre-effect lock check with the own-job rule in the planning-retry gate, the bounded 60-minute retry on the controller's periodic cycle, the `LOCK_ENABLED` flag (default false) with its wiring, the two lock-check metrics, the controller design doc update and the changelog entry.
</objective>

<context>
Read these files in full before changing anything:

- `pkg/command/planning_retry.go` — `PlanningRetryGate`, `NewPlanningRetryGate`, `planningRetryGate`, `Handle`, `escalate`, `buildEscalationChange`, `buildRetryChange`, `matchesRetryGate`, `prCommenter.PostComment`, `g.metrics.PlanningRetryTotal("exhausted")`, `firstEscalation`, `taskRelPath`.
- `pkg/command/task_result_executor.go` — `NewTaskResultExecutor` (calls `retryGate.Handle` before `writer.WriteResult`).
- `pkg/command/planning_retry_test.go`, `pkg/command/planning_retry_integration_test.go` — the existing gate tests and constructor call sites.
- `pkg/lock/client.go`, `pkg/lock/live.go` from prompt 1 — `Client`, `NewClient`, `NewClientWithTimeout`, `State`, `Live`, `Expired`, `Free`, `SkewMargin`.
- `pkg/vaultapi/client.go` — `Client`, `Task`, `ReadTask`, `PatchTaskWithBody`; `current.Frontmatter` is `map[string]any`; `lib.TaskFrontmatter(current.Frontmatter).CurrentJob()` is the safe accessor for `current_job`.
- `pkg/prcomment/pr_commenter.go` — `PRCommenter`, `PostComment`.
- `pkg/factory/factory.go` — `CreateCommandConsumer`, `newCommandExecutors` and the `NewPlanningRetryGate` call (~line 138); the gate is passed to `NewTaskResultExecutor` (~line 157).
- `main.go` — `application` struct, flags, `components := []run.Func{...}`, `PollInterval` (`POLL_INTERVAL`, default 60 s), `metricsInterval` (5 min), `createHTTPServer`, `RedriveEnabled`/`RedriveInterval`.
- `pkg/metrics/metrics.go` — `PlanningRetryTotal`, the `Metrics` interface and the pre-initialised label sets in `init()`; `mocks/metrics.go`.
- `docs/controller-design.md` — the Frontmatter Merge table (the ownership rows) and the planning-retry sections (note: the doc still names `buildRetryModifyFn`/`buildEscalationModifyFn`; fix those names while editing).
- `CHANGELOG.md` — the release-bot convention: the bot renames `## Unreleased` to `## vX.Y.Z` and does not re-add it; create the heading when absent.

Coding-plugin guides (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md` — Ginkgo v2 / Gomega conventions
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-glog-guide.md` — `event=` key=value log style and V-levels
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-mocking-guide.md` — counterfeiter directive and fake usage
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md` — `errors.Wrapf` / `errors.Errorf` style
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-prometheus-metrics-guide.md` — metric naming and pre-initialisation
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-context-cancellation-in-loops.md` — loops stop on `ctx.Done()`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-licensing-guide.md` — the BSD header every new file carries

Verified facts (do not re-derive):
- The check response: `GET /api/v1/tasks/{id}/lock` → `200 {"task_id","path","lock_id","lock_valid_until","lock_job","status","phase","head_sha"}`; `503` on upstream failure; `404`; `400`. The controller reads `lock_id`, `lock_valid_until` and `lock_job`.
- `current_job` is the task's `current_job` frontmatter value from the fresh read `current` (`lib.TaskFrontmatter(current.Frontmatter).CurrentJob()`).
- `S` = 120 s. Use `lock.Free(state)`, `lock.Expired(state, now)`, `lock.Live(state, now)` from prompt 1.
- Own-job rule: live and `lock_job == current_job` (both non-empty) → `own_job` (proceed); live otherwise (another `lock_job`, an empty `lock_job`, an empty `current_job`, an unparseable `lock_valid_until` with a non-empty `lock_id`) → `locked` (suppress); check error (`503`, timeout, transport, `404`, unexpected status, `429`) → `error` (suppress); free/expired → `free` (proceed).
- Retry schedule: delays 1, 2, 4, 8 minutes, then every 10 minutes; drop 60 minutes after the initial suppression; attempts at 1, 3, 7, 15, 25, 35, 45 and 55 minutes (8 retry passes); a due entry is attempted within one periodic tick. The periodic cycle is `POLL_INTERVAL` (default 60 s) or the 5-minute `metricsInterval` when the scanner is trigger-only.
- `escalate` returns `(handled bool, err error)`; `NewTaskResultExecutor` falls through to `writer.WriteResult(ctx, req)` only when `handled == false`. `buildEscalationChange` sets `firstEscalation=false` once the body carries `retry 3/3:`; the escalation write names `phase`, `assignee`, `previous_assignee`, `target_vault`; the retry write names `planning_retry_count`, `phase`, `task_identifier`, `target_vault`.
- `PlanningRetryTotal` is pre-initialised for `retry` and `exhausted`; `exhausted` increments only when the escalation write lands.
- `pkg/command` and `pkg/result` have no glog capture helper; the scanner's `captureGlogWarnings` (`pkg/scanner/vault_scanner_internal_test.go`) is the repo's stderr-redirect pattern.
- The `Metrics` interface in `pkg/metrics/metrics.go` is what the gate holds; `mocks/metrics.go` is generated.
</context>

<requirements>
1. **`LOCK_ENABLED` flag and wiring.** Add `LockEnabled bool` (`required:"false" arg:"lock-enabled" env:"LOCK_ENABLED" usage:"Check the task-file lock before the planning-retry escalation; off disables the check and the retry" default:"false"`) to `application` in `main.go`. The gate is built in `pkg/factory/factory.go` (`newCommandExecutors`), so thread the dependency through the factory: change `factory.CreateCommandConsumer` to accept `lockClient lock.Client, lockEnabled bool` and return `(run.Func, run.Func, command.PlanningRetryGate)`, passing both values into `newCommandExecutors` → `command.NewPlanningRetryGate(...)`. In `main.go`: when `a.LockEnabled` is true, build `lock.NewClient(a.VaultAPIURL, a.GatewaySecret, "agent-task-controller")`; when false, pass `nil` and `false`. Keep the gate returned by `CreateCommandConsumer` — the same instance `NewTaskResultExecutor` uses — and, only when `a.LockEnabled` is true, append a run func to `components` that calls `gate.RunRetryLoop(ctx, interval)` with `interval = a.PollInterval` when `a.PollInterval > 0`, else `metricsInterval` (5 min). Never construct a second gate for the retry loop.

2. **Extend `PlanningRetryGate`.** Add to the interface (and the fake via `ROOTDIR=/workspace make generate`):

   ```go
   // RetryPending re-checks the pending suppressed escalations whose next attempt is
   // due and performs the escalation write and COMMENT for the ones now allowed.
   RetryPending(ctx context.Context)
   // RunRetryLoop calls RetryPending every interval until ctx is done.
   RunRetryLoop(ctx context.Context, interval time.Duration) error
   ```

   Add the lock client (nil when the lock is off), the lock-enabled flag and the retry state to `planningRetryGate`; update `NewPlanningRetryGate` (new parameters: `lockClient lock.Client`, `lockEnabled bool`) and every call site/test (`planning_retry_test.go`, `planning_retry_integration_test.go`, `planning_retry_lock_test.go` — created by prompt 2, update its `NewPlanningRetryGate` call to pass `nil, false`, `pkg/factory/factory.go`).

3. **Pre-effect check in `escalate`.** With `lockEnabled` true, after `current` is read and `buildEscalationChange` reports a change, and **before** the escalation write (`PatchTaskWithBody`) and the COMMENT: call `lockClient.Check(ctx, current.ID)` (the client's 15 s default timeout). Classify with the own-job rule from the verified facts; `currentJob` = `lib.TaskFrontmatter(current.Frontmatter).CurrentJob()`.
   - `free` or `own_job`: perform the escalation write and the COMMENT as today; count `agent_controller_lock_check_total{result="free"|"own_job"}`.
   - `locked`: write nothing, post nothing; log `glog.Infof("event=lock_check_skipped task=%s lock_job=%s", current.ID, lockJob)`; count `{result="locked"}`; add a pending entry; return `(true, nil)` from `escalate`.
   - `error`: write nothing, post nothing; log `glog.Warningf("event=lock_check_failed task=%s err=%v", current.ID, err)`; count `{result="error"}`; add a pending entry; return `(true, nil)` from `escalate`.
   On suppression `escalate` returns `(true, nil)` (handled=true) so `NewTaskResultExecutor` does not fall through to `writer.WriteResult`; nothing is written. The task stays in `planning` when suppressed; `PlanningRetryTotal("exhausted")` increments only when the escalation write lands. With `lockEnabled` false, no check call and no pending entry: today's behaviour exactly.

4. **Pending retry.** The pending entry holds `{taskID, req lib.Task, reason string, attempt int, nextAttemptAt time.Time, initialSuppressedAt time.Time}`, where `taskID` is `current.ID` from the fresh read that produced the suppression (never `req.TaskIdentifier`); in-memory, mutex-guarded; a restart loses it and the next failed result re-enters the gate. On first suppression, set `nextAttemptAt = now + 1 minute`; a second suppression for a task that already has a pending entry leaves the whole existing entry unchanged — `initialSuppressedAt`, `attempt`, `nextAttemptAt`, `req` and `reason` are kept (no reset, no duplicate entry). `RetryPending(ctx)`: snapshot the due entries under the mutex, release it before any network call, and re-lock to update or drop each entry. For each due entry (in order of `nextAttemptAt`): re-read the task (`client.ReadTask(ctx, taskID)`); when not found, not in `planning`, or the body already carries the `retry 3/3:` marker → drop with no write and no COMMENT; re-run the check with the own-job rule using the fresh `current`; `free`/`own_job` → perform the escalation write (`PatchTaskWithBody`) and the COMMENT exactly once (`firstEscalation` guard), count `{result="succeeded"}` (and `PlanningRetryTotal("exhausted")` through the shared escalation helper), drop; still `locked`/`error` → count `{result="retried"}`, `attempt++`, compute the next delay from the schedule by attempt number, clamping to the last entry (1, 2, 4, 8, 10, 10, 10, 10 minutes; `delays[min(attempt, len(delays)-1)]` — an out-of-range index must never panic); when the computed next due time would be past `initialSuppressedAt + 60 minutes` → log `glog.Warningf("event=lock_check_retry_exhausted task=%s", taskID)`, count `{result="exhausted"}`, drop. A retry whose `ReadTask` fails (other than not found) or whose `PatchTaskWithBody` fails logs a warning and keeps the entry pending for the next pass without counting `succeeded` (count `LockCheckRetryTotal("retried")` only when the retry pass ran and rescheduled, not on these error paths). Each retry's check also counts `agent_controller_lock_check_total` with its classification (`free`, `own_job`, `locked`, `error`). The escalation write/COMMENT logic is shared with `escalate` (one helper) so the single-write and single-comment guard is the same code path. A retry attempt uses the current clock (`currentDateTime.Now()`).

5. **Metrics in `pkg/metrics/metrics.go`.** Add `LockCheckTotal` (`agent_controller_lock_check_total`, label `result`, pre-initialised for `free, own_job, locked, error`) and `LockCheckRetryTotal` (`agent_controller_lock_check_retry_total`, label `result`, pre-initialised for `retried, succeeded, exhausted`), following the `PlanningRetryTotal` pattern. Expose them through the `Metrics` interface (the gate uses `metrics.Metrics`): add `LockCheckTotal(result string) prometheus.Counter` and `LockCheckRetryTotal(result string) prometheus.Counter` to the interface, the `defaultMetrics` implementation, and regenerate `mocks/metrics.go` via `ROOTDIR=/workspace make generate`.

6. **Tests** — extend `pkg/command/planning_retry_lock_test.go` (create it if absent; prompt 2 may already have added lock-preservation specs there — keep them; `package command_test`, Ginkgo, the existing command suite) with an `httptest.Server` implementing the check driven through the real `lock.NewClient`/`lock.NewClientWithTimeout` (not the generated `mocks.FakeLockClient`, so the HTTP path, headers and status contract are exercised), a fake `PRCommenter`, a fake `vaultapi.Client` (the existing fake) and an injected clock; assert metrics with the real `metrics.New()` and `testutil.ToFloat64(metrics.LockCheckTotal.WithLabelValues(...))` / `metrics.LockCheckRetryTotal.WithLabelValues(...)` (the existing `planning_retry_test.go` pattern), not the generated `mocks.Metrics` fake. Give the new `Describe`/`It` text a unique substring containing `LockCheck` (e.g. `Describe("LockCheck pre-effect", ...)`) so the verification focus selects these specs; add a log-capture helper to the suite (mirror `captureGlogWarnings` in `pkg/scanner/vault_scanner_internal_test.go`) for the event assertions. Cover:
   - check branches: `free` (no lock) → escalation write + COMMENT; `own_job` (live, `lock_job` == `current_job`) → write + COMMENT; `locked` with another `lock_job` → no write, no COMMENT, `event=lock_check_skipped`, `{result="locked"}`, pending scheduled; `locked` with an empty `lock_job` → same; `locked` with an empty `current_job` → same; expired → write + COMMENT, `{result="free"}`; unparseable `lock_valid_until` with `lock_id` and `lock_job` == `current_job` → `own_job`; unparseable with another `lock_job` → `locked`; `503`, timeout (short injected timeout), `404`, `429`, an unexpected status, and an unreachable server → no write, no COMMENT, `event=lock_check_failed`, `{result="error"}`, pending scheduled; the check request is sent before the escalation write and the COMMENT, addressed by `current.ID`, with no lock fields in query or headers.
   - retry: initial check 503 → pending due at +1 min; advance the injected clock 1 minute, `RetryPending` → check 503, `{result="retried"}` 1, next due +3 min; advance to +3 min, `RetryPending` → free → the escalation write and exactly one COMMENT, `{result="succeeded"}` 1; exactly one escalation write and one COMMENT, `LockCheckRetryTotal{result="exhausted"}` 0 (while `PlanningRetryTotal{result="exhausted"}` is 1 through the shared escalation helper). With the check failing on every pass: retries at 1, 3, 7, 15, 25, 35, 45, 55 minutes (8 passes, `retried` 8), the 55-minute pass logs `event=lock_check_retry_exhausted` and counts `exhausted` 1, no retry at 65 minutes, no COMMENT. A retry whose fresh read shows the task not in `planning` or already carrying `retry 3/3:` → dropped with no write and no COMMENT; a retry whose `ReadTask` fails (non-404) or `PatchTaskWithBody` fails keeps the entry pending; a second suppression for a task with a pending entry keeps the existing `initialSuppressedAt` and attempt count; `RunRetryLoop` with a short interval ticks and stops on ctx cancel.
   - `LOCK_ENABLED=false` (default) → no check request, the escalation write and COMMENT run as today; the existing `planning_retry_test.go` and `planning_retry_integration_test.go` assertions pass.

7. **Docs and changelog.** `docs/controller-design.md`: add the lock-field ownership row to the Frontmatter Merge table (`lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until`, `lock_keys` — on-disk wins, absent stays absent, `lock_keys` never unioned, the result PATCH carries no lock key), a section on the pre-effect lock check (own-job rule, `lock_job` vs `current_job`, fail closed, `LOCK_ENABLED` default false) and the 60-minute retry with growing distance; fix the stale `buildRetryModifyFn`/`buildEscalationModifyFn` names to `buildRetryChange`/`buildEscalationChange`. `CHANGELOG.md`: `## Unreleased` entry naming the task-file lock (create the heading when absent; never two `## Unreleased` headings).

8. Before finishing, re-run `<verification>` and walk requirements 1-7 against the diff.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass; `ROOTDIR=/workspace make precommit` must exit 0.
- With `LOCK_ENABLED=false` (the default) no check client is constructed, no check call is made, no retry loop runs, and the escalation behaves exactly as today.
- The controller only checks the lock: it never calls the take or release routes and never writes a `lock_*` field.
- The check is a read-only `GET`; a failed check fails closed (no escalation write, no COMMENT) and schedules a retry.
- The gateway secret is sent only as `X-Gateway-Secret` and is never logged; a lock-check error string must not echo request headers or the secret.
- The escalation write happens only when the check allows; the `firstEscalation` guard keeps the write and the COMMENT single; `exhausted` increments only when the escalation write lands.
- Errors wrapped with `github.com/bborbe/errors`; `glog` `event=` style; timestamps from the injected `libtime.CurrentDateTimeGetter`; new Prometheus series pre-initialised in `init()`; Ginkgo/Gomega v2; Counterfeiter fakes; never hand-edit `mocks/`.
- No new runtime dependency.
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — exits 0.
- `go test ./pkg/command/ -v -args -ginkgo.focus='LockCheck' > /tmp/lockgate.out 2>&1; grep -q 'SUCCESS!' /tmp/lockgate.out && grep -q 'Ran [1-9]' /tmp/lockgate.out`
- `go test ./pkg/lock/... -v > /tmp/lockcheck.out 2>&1; grep -q 'SUCCESS!' /tmp/lockcheck.out && grep -q 'Ran [1-9]' /tmp/lockcheck.out`
- `go test ./pkg/command/ -v -args -ginkgo.focus='Planning' > /tmp/planning.out 2>&1; grep -q 'SUCCESS!' /tmp/planning.out && grep -q 'Ran [1-9]' /tmp/planning.out` — the existing planning-retry tests pass.
- `grep -n 'LOCK_ENABLED' main.go` — the flag is declared.
- `grep -rn --exclude='*_test.go' 'lock_check_skipped\|lock_check_failed\|lock_check_retry_exhausted' pkg/command/` — the three events exist.
- `grep -n 'agent_controller_lock_check_total\|agent_controller_lock_check_retry_total' pkg/metrics/metrics.go` — both metrics are declared.
- `grep -c 'lock_job' docs/controller-design.md` — prints ≥ 1.
- `grep -c 'lock_cluster' docs/controller-design.md` — prints ≥ 1.
- `grep -c 'lock_valid_until' docs/controller-design.md` — prints ≥ 1.
- `awk '/^## Unreleased/{f=1;next} /^## v/{f=0} f && /lock/' CHANGELOG.md | grep -q .` — the changelog entry exists.
- `test "$(grep -c '^## Unreleased$' CHANGELOG.md)" -eq 1` — exactly one `## Unreleased` heading.
</verification>
