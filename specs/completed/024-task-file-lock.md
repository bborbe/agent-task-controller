---
status: completed
approved: "2026-12-23T23:06:51Z"
generating: "2026-12-24T08:44:09Z"
prompted: "2026-12-24T08:44:09Z"
verifying: "2026-12-24T09:30:27Z"
completed: "2026-12-24T09:30:33Z"
branch: dark-factory/task-file-lock
task: 4e5a0b13-d062-5e53-ae80-34ad74e5c9aa
---

## Summary

- The controller treats the five lock fields in a task file as remote-authoritative in every write: the result merge keeps the on-disk values and never lets an agent payload set, change, remove or combine them; the field-level commands never write them; the other write paths preserve them.
- Before the planning-retry escalation writes its escalation fields or posts its COMMENT review on a pull request, the controller checks the task's lock through vault-api's real-fetch check.
- A lock held by the very job that delivered the failed result does not suppress the escalation; a lock held by another job, or a failed check, suppresses the escalation write and the comment (fail closed) and schedules a retry on the controller's periodic cycle for 60 minutes with growing distance.
- The controller only checks the lock; it never takes or releases one.
- The check is off by default: with the default configuration no check call is made and the controller behaves exactly as today.

## Problem

The controller is the writer that merges an agent's result payload into the task file. That payload is built from the `TASK_CONTENT` snapshot injected at spawn, so it can carry the lock fields as they stood before the run — a stale lock state that would overwrite the live lock, or combine two lock states, if the merge accepted it. The approved design ([[Lock Inside the Task File and Archive for Finished Tasks]], point 7) makes every other writer treat the lock fields as remote-authoritative: only the lock path writes them, and a merge never combines two lock states. The controller also posts a PR COMMENT review on a task's behalf when the planning-retry gate escalates; a task locked by a running executor must not get a stale escalation comment (design point 4: an outside effect requires a live, held lock). Two facts shape the check: the failed result reaches the controller before the executor sees the job end and releases the lock, so the lock the check usually sees belongs to the job that just delivered this result and must not suppress it; and when the escalation is suppressed, there may never be another failed result to retry it, so the controller must retry a suppressed escalation itself. The `LOCK_ENABLED` switch is the rollout gate: the controller is deployed before vault-api's lock calls are enabled, and a check against a vault-api with the lock off would answer 404 and fail closed on every escalation, so the switch defaults off and is turned on together with vault-api's `--lock-enabled`.

## Goal

With the lock off (default) the controller behaves exactly as today. With `LOCK_ENABLED=true`, before the planning-retry escalation writes the escalation fields or posts the COMMENT, the controller reads the task's lock through vault-api's check and compares the lock's `lock_job` with the job of the result: the result's own job's lock (or no lock, or an expired lock) lets the escalation proceed; another job's lock or a failed check suppresses the escalation write and the comment (fail closed) and schedules a 60-minute retry on the periodic cycle with growing distance, counted. In every configuration, no controller write path sets, changes or removes a lock field, and the result merge keeps the on-disk lock fields verbatim.

## Non-goals

- Taking or releasing a lock in the controller: the controller is not a lock holder.
- The executor's lock take, Job deadline, annotations, release and Job environment (a separate spec in `bborbe/agent-task-executor`).
- The worker's own pre-effect check call and the worker prompt line that names it as the last step before the review post (`bborbe/github-pr-review-agent`).
- The vault-api lock endpoints, the live-lock list, the git-rest lock path and the fetch endpoint.
- Archiving finished pages.
- The scanner's reads of task files (the scanner does not write lock fields; its only write is the `trigger_count` reset, covered here).

## Assumptions

- vault-api exposes the lock check behind its `--lock-enabled` flag (default false): `GET /api/v1/tasks/{id}/lock` answers `200 {"task_id","path","lock_id","lock_valid_until","lock_job","status","phase","head_sha"}` from the git-rest endpoint that really fetches the served branch; `lock_id` and `lock_job` are empty when the task file has no lock; `503` on any upstream failure or unexpected answer (never reported as free or taken); `404` unknown task; `400` invalid path. The controller reads `lock_id`, `lock_valid_until` and `lock_job` and ignores `status` and `phase` (the executor uses those). vault-api's check timeout is 10 s, so the controller's check client uses 15 s (the server's 503 answers before the client cancels). git-rest and vault-api have been told to add `lock_job`, `status` and `phase` to the check response.
- The controller addresses the task by its `task_identifier` from the fresh read of the task (`current.ID`), not from a stale payload; it sends the existing `GatewaySecret` as the `X-Gateway-Secret` header with initiator `agent-task-controller` (the same pair `pkg/vaultapi.NewClient` sends).
- The job of the result is the task's `current_job` frontmatter value from the fresh read (`current.Frontmatter["current_job"]`), written by the executor when it spawns the Job. The lock's job is the check response's `lock_job` (the task file's `lock_job` field at the fetched remote head).
- Own-job rule: a live lock whose `lock_job` equals `current_job` (both non-empty) belongs to the job that delivered this result and does not suppress; a live lock whose `lock_job` is empty or differs, or a live lock when `current_job` is empty, belongs to another (or unknown) job and suppresses.
- `S` is the 2-minute skew margin; `lock_valid_until` is RFC3339 UTC. A lock is live when `lock_id` is non-empty and (`lock_valid_until` is unparseable or `lock_valid_until + S >= now` on the controller's clock); expired when `lock_valid_until + S < now`; free when `lock_id` is empty.
- The lock fields are the five keys of the design: `lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until`, `lock_keys`.
- The result PATCH's admitted-field filter (`lib.TaskPatchFieldAdmitted`) does not admit any `lock_*` key, so the result PATCH omits them; the merge pin is still the protection (if a future API admits them, the on-disk value wins).
- The retry of a suppressed escalation runs on the controller's periodic cycle — the scanner's poll interval (`POLL_INTERVAL`, default 60 s), and the 5-minute metrics ticker when the scanner is trigger-only — with growing distance: delays of 1, 2, 4 and 8 minutes, then every 10 minutes; the pending entry is dropped 60 minutes after the initial suppression (attempts at 1, 3, 7, 15, 25, 35, 45 and 55 minutes — 8 retry passes; a due entry is attempted within one periodic tick). A 60-minute window covers the storage outages seen today (30 minutes and more) with margin; the growing distance keeps the check load low. `agent_controller_lock_check_retry_total{result}` (`retried`, `succeeded`, `exhausted`, pre-initialised) counts the passes. The pending entry is in memory (a restart loses it; the next failed result re-enters the gate). The escalation write happens only when the check allows; the existing `buildEscalationChange`/`firstEscalation` guard keeps the write and the COMMENT single.
- The planning-retry escalation runs before the escalation write, so a suppressed escalation writes no `retry 3/3:` marker and leaves the task in `planning`. `agent_controller_planning_retry_total{result="exhausted"}` increments only when the escalation write lands, never on suppression.

## Acceptance Criteria

- [ ] **AC1 — The result merge keeps the on-disk lock fields verbatim and never lets an agent payload set, change, remove or combine them.** Evidence: `MergeFrontmatter` tests assert: on-disk lock fields plus incoming stale/different lock fields → the merged map keeps the on-disk values verbatim and reports each discarded field as a guard decision; incoming lock fields with none on disk → absent from the merged map and reported as a guard decision; on-disk lock fields plus an incoming payload without lock fields → preserved; an incoming `lock_keys` list that differs is replaced by the on-disk list (never a union); a full result write-back test re-reads a file carrying lock fields and writes a payload carrying the spawn-time lock fields, and the file on disk keeps the current lock fields; the PATCH body built for that write contains no `lock_*` key.
- [ ] **AC2 — No controller write path sets, changes or removes a lock field.** Evidence: `update-frontmatter` with a command naming `lock_id` (or any of the five) sends a PATCH with no `lock_*` key and logs `event=lock_field_dropped` with the task and field; `increment-frontmatter` naming a `lock_*` field returns a plain error (failure result published, nothing written); `complete-task` leaves a file's lock fields unchanged; the scanner `trigger_count` reset leaves a file's lock fields unchanged; `create-task` with a `lock_*` key in its command frontmatter writes a file with no `lock_*` key and logs `event=lock_field_dropped`; `grep -rnE 'lock_(cluster|job|id|valid_until|keys)' pkg/ --include='*.go' | grep -v '_test.go'` matches only the guard list in `pkg/result/result_writer.go`, the check client in `pkg/lock/`, and read/log lines in `pkg/command/planning_retry.go` — no write payload builder sets a `lock_*` key.
- [ ] **AC3 — Before the planning-retry escalation, the controller checks the lock; another job's lock or a failed check suppresses the escalation write and the comment, the result's own job's lock does not.** Evidence: with `LOCK_ENABLED=true` and a test server implementing `GET /api/v1/tasks/{id}/lock`: (a) a live lock with `lock_job` different from the task's `current_job` → no escalation write and no GitHub COMMENT request, `event=lock_check_skipped` logged with the task and `lock_job`, `agent_controller_lock_check_total{result="locked"}` increments by 1, and a pending retry is scheduled; (a2) a live lock with `lock_job` equal to the task's `current_job` (both non-empty) → the escalation write and the COMMENT run as today, `{result="own_job"}` increments; (a3) a live lock with an empty `lock_job` → no escalation write, no COMMENT, `event=lock_check_skipped`, `{result="locked"}`, pending retry scheduled; a live lock with an empty `current_job` → same; (b) no lock (`lock_id` empty) → escalation write and COMMENT as today, `{result="free"}` increments; (c) an expired lock (`lock_valid_until + S < now`) → escalation write and COMMENT as today, `{result="free"}` increments; (d) the suppression branches, each with its own event and result: `503` → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`, pending retry scheduled; timeout (the client timeout is injectable; the test uses a short value) → same; unreachable server → same; `404` → same; unexpected status → same; a non-empty `lock_id` with an unparseable `lock_valid_until` → live: `lock_job` equal to `current_job` → escalation and COMMENT, `{result="own_job"}`; otherwise no escalation write, no COMMENT, `event=lock_check_skipped`, `{result="locked"}`, pending retry scheduled; (e) the check request is sent before any escalation write or COMMENT request, is addressed by `current.ID`, and sends no lock fields in its query or headers.
- [ ] **AC4 — Off by default: nothing changes with `LOCK_ENABLED=false`.** Evidence: with the default config the test server records no lock-check request and the escalation write and COMMENT run as today; the existing controller test suites' assertions pass unchanged (constructor call sites updated mechanically where the new dependency is added); a test flips `LOCK_ENABLED=true` and shows the check request is recorded.
- [ ] **AC5 — `make precommit` exits 0.**
- [ ] **AC6 — `CHANGELOG.md` gains a `## Unreleased` section carrying the entry, and `docs/controller-design.md` records the lock-field ownership, the own-job rule and the retry.** Evidence: `awk '/^## Unreleased/{f=1;next} /^## v/{f=0} f && /lock/' CHANGELOG.md` returns ≥ 1 line; `grep -c 'lock_cluster' docs/controller-design.md` ≥ 1, `grep -c 'lock_valid_until' docs/controller-design.md` ≥ 1, `grep -c 'lock_job' docs/controller-design.md` ≥ 1, and the section names the five fields, the own-job rule and the bounded retry.
- [ ] **AC7 — A suppressed escalation retries itself on the periodic cycle for 60 minutes with growing distance, with a metric.** Evidence: with `LOCK_ENABLED=true`, an injected clock and a test server whose check fails twice (503) and then returns a free lock: the initial result's check fails (503) → suppressed, pending scheduled with the first retry due at +1 minute; advancing the clock 1 minute and running the retry pass → the check answers 503, `agent_controller_lock_check_retry_total{result="retried"}` increments by 1, next retry due at +3 minutes (1+2); advancing to +3 minutes and running the pass → the check returns a free lock, the escalation write and exactly one GitHub COMMENT request, `{result="succeeded"}` increments by 1; exactly one escalation write and one COMMENT, `{result="exhausted"}` 0; with the check failing on every pass, retries run at 1, 3, 7, 15, 25, 35, 45 and 55 minutes (8 passes, `retried` 8), the pass at 55 minutes logs `event=lock_check_retry_exhausted` and increments `{result="exhausted"}` by 1, no retry runs at 65 minutes (the entry is dropped at 60 minutes), and no COMMENT is posted; a retry whose fresh task read shows the task is no longer in `planning` or already carries the `retry 3/3:` marker drops the pending entry with no write and no COMMENT.

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

- `make precommit`
- `go test ./pkg/result -ginkgo.focus 'Lock'`
- `go test ./pkg/command -ginkgo.focus 'Lock'`
- `go test ./pkg/lock/...`
- `go test ./pkg/result ./pkg/command -ginkgo.focus 'Merge'` (existing merge suites unchanged)
- `grep -rnE 'lock_(cluster|job|id|valid_until|keys)' pkg/ --include='*.go' | grep -v '_test.go'` (matches only the guard list, the check client and read/log lines; no write payload builder sets a `lock_*` key)

## Desired Behavior

1. **Configuration and default.** `LOCK_ENABLED` (env, default `false`) enables the lock check and its retry. When `false`, the controller constructs no lock client, makes no lock call, runs no retry pass, and performs the planning-retry escalation and COMMENT exactly as today. The lock-field guard in the result merge is always active and inert when no lock field exists in either the on-disk file or the incoming payload.
2. **Lock fields are remote-authoritative in the result merge.** The five keys `lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until` and `lock_keys` are pinned to the on-disk values: when the on-disk file carries the key, the on-disk value wins verbatim and a differing incoming value is reported as a guard decision; when the on-disk file does not carry the key, an incoming value is dropped (absent from the merged map) and reported as a guard decision; an incoming `lock_keys` list is never unioned with the on-disk list — the on-disk list is kept verbatim. The merge never produces a lock state assembled from two sides, and the result PATCH carries no `lock_*` key.
3. **Other controller write paths never write lock fields.** `update-frontmatter` drops any `lock_*` key from the command's updates before building the PATCH and logs `event=lock_field_dropped`; `increment-frontmatter` naming a `lock_*` field is refused with a plain error (failure result, nothing written); `complete-task` and the scanner `trigger_count` reset preserve the file's existing lock fields unchanged; `create-task` strips any `lock_*` key from the command frontmatter and logs `event=lock_field_dropped`; the planning-retry retry write changes only `planning_retry_count`, `phase`, `task_identifier` and `target_vault`, and the escalation write changes only `phase`, `assignee`, `previous_assignee` and `target_vault` — both preserve lock fields.
4. **Pre-effect lock check with the own-job rule.** With `LOCK_ENABLED=true`, after the gate has read the task (`current`) and decided the escalation is due, and before the escalation write or the COMMENT, the controller calls `GET /api/v1/tasks/{current.ID}/lock` on vault-api (the real-fetch check, 15 s timeout) and reads the task's `current_job` from `current`. It classifies: no lock (`lock_id` empty) or expired (`lock_valid_until + S < now`) → `free`, proceed; live and `lock_job` equals the non-empty `current_job` → `own_job`, proceed; live otherwise (another job's lock, an empty `lock_job`, or an empty `current_job`; an unparseable `lock_valid_until` counts as live) → `locked`, suppress; check error (`503`, timeout, transport error, `404`, unexpected status) → `error`, suppress. On `free` or `own_job` it performs the escalation write and the COMMENT as today and counts the result. On `locked` or `error` it writes nothing and posts nothing, logs `event=lock_check_skipped` (with the task and `lock_job`) or `event=lock_check_failed`, counts the result, and schedules a pending retry for the task. The task stays in `planning` when suppressed; the `exhausted` metric increments only when the escalation write lands.
5. **Retry of a suppressed escalation for 60 minutes with growing distance.** A pending entry (task identifier, the request snapshot and reason needed to rebuild the escalation, attempt count, next attempt time) is retried on the controller's periodic cycle — the scanner's poll interval (`POLL_INTERVAL`, default 60 s), and the 5-minute metrics ticker when the scanner is trigger-only — with delays of 1, 2, 4 and 8 minutes, then every 10 minutes; the entry is dropped 60 minutes after the initial suppression (attempts at 1, 3, 7, 15, 25, 35, 45 and 55 minutes). Each retry re-reads the task (`current`), checks it is still in `planning` and has no `retry 3/3:` marker (otherwise the pending entry is dropped with no write), re-runs the lock check with the own-job rule, and when allowed performs the escalation write and the COMMENT exactly once (the existing `firstEscalation` guard keeps it single), counts `succeeded` and drops the entry; when still suppressed it counts `retried`, increments the attempt count and sets the next due time; when the next due time would be past 60 minutes from the initial suppression it logs `event=lock_check_retry_exhausted`, counts `exhausted` and drops the entry. A retry pass whose fresh read or escalation write fails advances on the same growing-distance schedule and exhausts at the 60-minute window like any other retry pass. A 60-minute window covers the storage outages seen today (30 minutes and more) with margin. The pending set is in memory; a restart loses it and the next failed result re-enters the gate.
6. **Observability.** The controller counts lock-check outcomes (`agent_controller_lock_check_total{result}` with the closed result set `free`, `own_job`, `locked`, `error`, pre-initialised at 0), retry outcomes (`agent_controller_lock_check_retry_total{result}` with `retried`, `succeeded`, `exhausted`, pre-initialised at 0), and logs the events above with the task identifier.
7. **No lock take or release in the controller.** The controller never calls the take or release routes and never writes a lock field; the lock's holder is always an executor.

## Constraints

- No new runtime dependency; the lock check client lives in `pkg/lock`, uses `net/http` with the gateway headers `X-Gateway-Secret` / `X-Gateway-Initator` (the misspelling is load-bearing), and its timeout is injectable (the timeout test uses a short value; the default is 15 s). The contract is `GET /api/v1/tasks/{id}/lock` with those headers.
- Errors are wrapped with `github.com/bborbe/errors`; logging uses the repository's existing `glog` style with `event=` tokens; timestamps come from the injected `libtime.CurrentDateTimeGetter`; new Prometheus series are pre-initialised in `init()`.
- New unit and integration tests use Ginkgo v2 / Gomega with Counterfeiter mocks.
- With `LOCK_ENABLED=false` every existing controller test suite's assertions pass unchanged; constructor call sites are updated mechanically where the new dependency is added.
- Rollout order: the controller image ships with `LOCK_ENABLED=false`; the flag is turned on together with vault-api's `--lock-enabled`, because a check against a vault-api with the lock off answers 404 and would fail closed on every escalation. The own-job rule needs `lock_job` in the check response; the flag is turned on only after git-rest and vault-api return `lock_job` (and `status`/`phase`), because a missing `lock_job` reads as empty and every own-job lock would suppress (degrading to the bounded retry, not a break).
- No cluster change; the rollout is a separate task.
- The controller's vault-api URL and gateway secret are the existing `VAULT_API_URL` and `GATEWAY_SECRET`; no new secret surface.

## Files Touched

New files:

- `pkg/lock/client.go` — the vault-api lock check client (reads `lock_id`, `lock_valid_until`, `lock_job`) and the live-lock predicate (`S = 2 minutes`), tests, Counterfeiter mock.
- `pkg/result/result_writer_lock_test.go`, `pkg/command/planning_retry_lock_test.go`, `pkg/scanner/vault_scanner_lock_internal_test.go`, and lock tests for the command executors (`pkg/command/task_update_frontmatter_executor_lock_test.go`, `pkg/command/task_increment_frontmatter_executor_lock_test.go`, `pkg/command/task_complete_task_executor_lock_test.go`, `pkg/command/task_create_task_executor_lock_test.go` — or extend the existing `*_test.go` files).

Modified files:

- `pkg/result/result_writer.go` — the lock-field guard list and its application in `MergeFrontmatter`.
- `pkg/command/planning_retry.go` — the pre-effect lock check with the own-job rule, the pending-escalation queue and the bounded retry pass.
- `pkg/command/task_update_frontmatter_executor.go` — drop `lock_*` keys from the command updates.
- `pkg/command/task_increment_frontmatter_executor.go` — refuse a `lock_*` field.
- `pkg/command/task_create_task_executor.go` — create stripping (complete-task's lock-field preservation needs no production change; covered by `task_complete_task_executor_lock_test.go`).
- `main.go` — `LOCK_ENABLED` flag, lock client wiring, the retry run func on the periodic cycle.
- `pkg/factory/factory.go` — lock check client into the planning-retry gate.
- `pkg/metrics/metrics.go` — `agent_controller_lock_check_total`, `agent_controller_lock_check_retry_total` and their pre-initialised result sets.
- `docs/controller-design.md` — lock-field ownership row in the Frontmatter Merge table, the own-job rule and the bounded retry.
- `CHANGELOG.md`.

Not touched (other workers' files):

- `pkg/scanner/vault_scanner.go` — the `trigger_count` reset already changes only its named field; no edit, only the preservation test.
- `pkg/prcomment/pr_commenter.go` — the COMMENT poster itself is unchanged; the check sits before its caller.
- No open controller PR touches these files except the draft `sentry-fix/nuke-dev-hm` (#180), which is unrelated.

## Failure Modes

| Trigger | Expected behaviour | Detection | Concurrency | Recovery | Reversibility |
|---|---|---|---|---|---|
| Agent result payload carries stale lock fields | on-disk lock fields kept verbatim; incoming discarded and reported as a guard decision | `ownership guard kept on-disk` log line; test | result write vs a concurrent lock commit | none needed; the lock stays as the remote holds it | reversible |
| Incoming lock fields with none on disk | dropped from the merged map; guard decision | guard log line; test | result write vs a release commit | none needed | reversible |
| Command names a `lock_*` field | update-frontmatter drops it (`event=lock_field_dropped`); increment-frontmatter refuses it (failure result); create-task strips it | event log; failure result; test | command vs lock holder | caller uses the lock endpoint | reversible |
| Live lock belongs to the result's own job (`lock_job == current_job`) | escalation write and COMMENT proceed as today | `agent_controller_lock_check_total{result="own_job"}` | result arrives before the executor releases | none needed | n/a |
| Live lock belongs to another job | no escalation write and no COMMENT; pending retry scheduled | `event=lock_check_skipped`; `{result="locked"}` | controller vs the other job holding the lock | retried on the periodic cycle; the other job's release makes the next retry succeed | reversible |
| Lock check answers `503`/timeout/unreachable/`404`/unexpected status | no escalation write and no COMMENT (fail closed); pending retry scheduled | `event=lock_check_failed`; `{result="error"}` | n/a | retried on the periodic cycle for 60 minutes with growing distance; then `exhausted` | reversible |
| Retry succeeds after a suppression | escalation write and COMMENT exactly once | `agent_controller_lock_check_retry_total{result="succeeded"}` | n/a | none needed | reversible |
| Retry exhausted after 60 minutes | no escalation write and no COMMENT; entry dropped | `event=lock_check_retry_exhausted`; `agent_controller_lock_check_retry_total{result="exhausted"}` | n/a | operator inspects the task (still in `planning`; no alert exists for exhaustion); the next failed result re-enters the gate | reversible |
| Lock check answers `429` | treated as a check error: no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`, pending retry scheduled | `event=lock_check_failed` | vault-api throttling | retried on the periodic cycle for 60 minutes with growing distance | reversible |
| Task has no lock or an expired lock | escalation write and COMMENT as today | `{result="free"}` | n/a | none needed | n/a |
| Non-empty `lock_id` with unparseable `lock_valid_until` | treated as live; own job → proceed; otherwise suppress and retry | `event=lock_check_skipped` or `{result="own_job"}` | clock/format drift | fix the lock value; fail closed is the safe direction | reversible |
| Crash between the escalation write and the COMMENT | escalation write landed, COMMENT not posted; the next result sees `retry 3/3:` and does not repost | on-disk `retry 3/3:` marker; `planning_retry_count` | partial progress | manual — operator inspects the task file and re-runs the gate after removing the `retry 3/3:` marker if a repost is wanted | partial |
| GitHub rate limiting (`429`) on the COMMENT | COMMENT failed; escalation write stays; logged by the existing poster path | existing `planning-retry: github COMMENT post failed` warning | n/a | next escalation attempt / operator | reversible |
| `LOCK_ENABLED` left false | no check call, no retry pass; behaviour unchanged | no check request recorded | n/a | turn the flag on together with vault-api's lock-enabled | n/a |

## Security / Abuse Cases

- The controller never writes a lock field; every write path pins or preserves the on-disk values.
- The lock check is a read (`GET`) only; the controller holds no lock and never takes or releases one.
- The gateway secret is sent only as the `X-Gateway-Secret` header and is never logged.
- The lock-check URL is built from the configured `VAULT_API_URL` and the task identifier, never from task content.
- A failed check fails closed (no escalation write, no COMMENT), so an unreachable vault-api cannot produce an outside effect on a task whose lock state is unknown.

## Suggested Decomposition

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | `pkg/lock` check client and live-lock predicate, tests, mock (unit building block) | 6 | — | — |
| 2 | Result merge lock-field guard and tests | 2, 7 | 1 | — |
| 3 | Frontmatter command / complete / create / scanner lock-field preservation and command refusal | 3, 7 | 2 | 2 |
| 4 | Pre-effect lock check with the own-job rule before the planning-retry escalation, flag and wiring, metric | 1, 4, 6 | 3, 4 | 1 |
| 5 | Bounded retry of suppressed escalations on the periodic cycle, retry metric | 5, 6 | 7 | 4 |
| 6 | Docs, CHANGELOG, `make precommit` sweep | — | 5, 6 | 1–5 |

DB7 (no lock take or release in the controller) is enforced across prompts 1–3: the only lock client built is the read-only check client.

## Alternatives Considered

- **Gate only the COMMENT and keep the escalation write.** Rejected: the escalation write plants the `retry 3/3:` marker, after which the gate never posts the comment — a suppressed comment would be lost permanently. Checking before the write keeps the escalation retryable.
- **Compare `lock_id` with the job of the result.** The controller has no `lock_id`; the job of the result is its `current_job` (the Job name) and the check returns `lock_job` (the same Job name), so `lock_job == current_job` is the direct comparison.
- **Rely on the next failed result to retry a suppressed escalation.** Rejected: after the third failed attempt there may never be another failed result; the escalation must retry itself, bounded, on the periodic cycle.
- **Have the controller take a lock for its own comment.** Rejected: the controller is not a job holder and has no `lock_id`; its check is read-only and asks only whether the task is locked live.
- **Check the lock only from the vault-api index (no real fetch).** Rejected: the index lags up to 30 s, so a lock taken seconds ago could be missing and a stale escalation comment would post; the design requires the real-fetch check.
- **Default the check on.** Rejected as a rollout risk: a controller checking a vault-api whose lock calls are off gets 404 and fails closed on every escalation; the flag is turned on with vault-api's `--lock-enabled`.
- **Reuse the existing vault-api client for the check.** It would save a client, but the spec keeps the lock contract in `pkg/lock` so the lock rule has one home; the contract is the route and the gateway headers either way.

## Do-Nothing Option

The controller's result merge keeps accepting the agent's spawn-time snapshot for every field, so a result write can overwrite or clear the live lock fields or combine two lock states, breaking the remote-as-referee rule the design rests on. The planning-retry escalation can post a COMMENT on a task another cluster is actively running. The task-file lock would have no safe writer besides the lock path, and the goal's SC2 (no task runs twice) stays exposed to a controller write racing a lock commit.
