---
status: draft
created: "2026-12-23"
---

## Summary

- The controller treats the five lock fields in a task file as remote-authoritative in every write: the result merge keeps the on-disk values and never lets an agent payload set, change, remove or combine them; the field-level commands never write them; the other write paths preserve them.
- Before the planning-retry escalation posts its COMMENT review on a pull request, the controller checks the task's lock through vault-api's real-fetch check; a live lock or a failed check suppresses the escalation and the comment, fail closed.
- The controller only checks the lock; it never takes or releases one.
- The check is off by default: with the default configuration no check call is made and the controller behaves exactly as today.

## Problem

The controller is the writer that merges an agent's result payload into the task file. That payload is built from the `TASK_CONTENT` snapshot injected at spawn, so it can carry the lock fields as they stood before the run — a stale lock state that would overwrite the live lock, or combine two lock states, if the merge accepted it. The approved design ([[Lock Inside the Task File and Archive for Finished Tasks]], point 7) makes every other writer treat the lock fields as remote-authoritative: only the lock path writes them, and a merge never combines two lock states. The controller also posts a PR COMMENT review on a task's behalf when the planning-retry gate escalates; a task locked by a running executor must not get a stale escalation comment (design point 4: an outside effect requires a live, held lock). The controller has no lock holder identity, so its check is "is this task locked live by anyone" — a live lock or an unreachable remote suppresses the escalation and the comment. The `LOCK_ENABLED` switch is the rollout gate: the controller is deployed before vault-api's lock calls are enabled, and a check against a vault-api with the lock off would answer 404 and fail closed on every escalation, so the switch defaults off and is turned on together with vault-api's `--lock-enabled`.

## Goal

With the lock off (default) the controller behaves exactly as today. With `LOCK_ENABLED=true`, before the planning-retry escalation writes the escalation fields or posts the COMMENT, the controller reads the task's lock through vault-api's check; a live lock or a failed check means no escalation write and no comment (fail closed), a free or expired lock means the escalation proceeds as today. In every configuration, no controller write path sets, changes or removes a lock field, and the result merge keeps the on-disk lock fields verbatim.

## Non-goals

- Taking or releasing a lock in the controller: the controller is not a lock holder.
- The executor's lock take, Job deadline, release and Job environment (a separate spec in `bborbe/agent-task-executor`).
- The worker's own pre-effect check call and the worker prompt line that names it as the last step before the review post (`bborbe/github-pr-review-agent`).
- The vault-api lock endpoints, the live-lock list, the git-rest lock path and the fetch endpoint.
- Archiving finished pages.
- The scanner's reads of task files (the scanner does not write lock fields; its only write is the `trigger_count` reset, covered here).

## Assumptions

- vault-api exposes the lock check behind its `--lock-enabled` flag (default false): `GET /api/v1/tasks/{id}/lock` answers `200 {"task_id","path","lock_id","lock_valid_until","head_sha"}` from the git-rest endpoint that really fetches the served branch; `lock_id` and `lock_valid_until` are empty when the task file has no lock; `503` on any upstream failure or unexpected answer (never reported as free or taken); `404` unknown task; `400` invalid path. vault-api's check timeout is 10 s, so the controller's check client uses 15 s (the server's 503 answers before the client cancels).
- The controller addresses the task by its `task_identifier` from the fresh read of the task (`current.ID`), not from a stale payload; it sends the existing `GatewaySecret` as the `X-Gateway-Secret` header with initiator `agent-task-controller` (the same pair `pkg/vaultapi.NewClient` sends).
- `S` is the 2-minute skew margin; `lock_valid_until` is RFC3339 UTC. A lock is live when `lock_id` is non-empty and (`lock_valid_until` is unparseable or `lock_valid_until + S >= now` on the controller's clock); expired when `lock_valid_until + S < now`; free when `lock_id` is empty.
- The lock fields are the five keys of the design: `lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until`, `lock_keys`.
- The result PATCH's admitted-field filter (`lib.TaskPatchFieldAdmitted`) does not admit any `lock_*` key, so the result PATCH omits them; the merge pin is still the protection (if a future API admits them, the on-disk value wins).
- The planning-retry escalation runs before the escalation write, so a suppressed escalation writes no `retry 3/3:` marker and leaves the task in `planning`; the next failed result re-enters the gate. `agent_controller_planning_retry_total{result="exhausted"}` increments only when the escalation write lands, never on suppression.

## Acceptance Criteria

- [ ] **AC1 — The result merge keeps the on-disk lock fields verbatim and never lets an agent payload set, change, remove or combine them.** Evidence: `MergeFrontmatter` tests assert: on-disk lock fields plus incoming stale/different lock fields → the merged map keeps the on-disk values verbatim and reports each discarded field as a guard decision; incoming lock fields with none on disk → absent from the merged map; on-disk lock fields plus an incoming payload without lock fields → preserved; an incoming `lock_keys` list that differs is replaced by the on-disk list (never a union); a full result write-back test re-reads a file carrying lock fields and writes a payload carrying the spawn-time lock fields, and the file on disk keeps the current lock fields; the PATCH body built for that write contains no `lock_*` key.
- [ ] **AC2 — No controller write path sets, changes or removes a lock field.** Evidence: `update-frontmatter` with a command naming `lock_id` (or any of the five) sends a PATCH with no `lock_*` key and logs `event=lock_field_dropped` with the task and field; `increment-frontmatter` naming a `lock_*` field returns a plain error (failure result published, nothing written); `complete-task` leaves a file's lock fields unchanged; the scanner `trigger_count` reset leaves a file's lock fields unchanged; `create-task` with a `lock_*` key in its command frontmatter writes a file with no `lock_*` key and logs `event=lock_field_dropped`; `grep -rnE 'lock_(cluster|job|id|valid_until|keys)' pkg/ --include='*.go' | grep -v '_test.go'` matches only the guard list in `pkg/result/result_writer.go`, the check client in `pkg/lock/`, and read/log lines in `pkg/command/planning_retry.go` — no write payload builder sets a `lock_*` key.
- [ ] **AC3 — Before the planning-retry escalation, the controller checks the lock through vault-api; a live lock or a failed check suppresses the escalation write and the comment.** Evidence: with `LOCK_ENABLED=true` and a test server implementing `GET /api/v1/tasks/{id}/lock`: (a) a live lock (`lock_id` non-empty, `lock_valid_until + S >= now`) → no escalation write and no GitHub COMMENT request, `event=lock_check_skipped` logged with the task and `lock_id`, and `agent_controller_lock_check_total{result="locked"}` increments by 1; (b) no lock (`lock_id` empty) → escalation write and COMMENT as today, `{result="free"}` increments; (c) an expired lock (`lock_valid_until + S < now`) → escalation write and COMMENT as today, `{result="free"}` increments; (d) the suppression branches, each with its own event and result: `503` → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`; timeout (the client timeout is injectable; the test uses a short value) → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`; unreachable server → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`; `404` → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`; unexpected status → no escalation write, no COMMENT, `event=lock_check_failed`, `{result="error"}`; non-empty `lock_id` with an unparseable `lock_valid_until` → no escalation write, no COMMENT, `event=lock_check_skipped`, `{result="locked"}`; (e) the check request is sent before any escalation write or COMMENT request, is addressed by `current.ID`, and sends no lock fields in its query or headers.
- [ ] **AC4 — Off by default: nothing changes with `LOCK_ENABLED=false`.** Evidence: with the default config the test server records no lock-check request and the escalation write and COMMENT run as today; the existing controller test suites' assertions pass unchanged (constructor call sites updated mechanically where the new dependency is added); a test flips `LOCK_ENABLED=true` and shows the check request is recorded.
- [ ] **AC5 — `make precommit` exits 0.**
- [ ] **AC6 — `CHANGELOG.md` gains a `## Unreleased` section carrying the entry, and `docs/controller-design.md` records the lock-field ownership and the pre-effect check.** Evidence: `awk '/^## Unreleased/{f=1;next} /^## v/{f=0} f && /lock/' CHANGELOG.md` returns ≥ 1 line; `grep -c 'lock_cluster' docs/controller-design.md` ≥ 1, `grep -c 'lock_valid_until' docs/controller-design.md` ≥ 1, and the section names the five fields and the pre-effect check.

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

- `make precommit`
- `go test ./pkg/result -ginkgo.focus 'Lock'`
- `go test ./pkg/command -ginkgo.focus 'Lock'`
- `go test ./pkg/lock/...`
- `go test ./pkg/result ./pkg/command -ginkgo.focus 'Merge'` (existing merge suites unchanged)
- `grep -rnE 'lock_(cluster|job|id|valid_until|keys)' pkg/ --include='*.go' | grep -v '_test.go'` (matches only the guard list, the check client and read/log lines; no write payload builder sets a `lock_*` key)

## Desired Behavior

1. **Configuration and default.** `LOCK_ENABLED` (env, default `false`) enables the lock check. When `false`, the controller constructs no lock client, makes no lock call, and performs the planning-retry escalation and COMMENT exactly as today. The lock-field guard in the result merge is always active and inert when no lock field exists in either the on-disk file or the incoming payload.
2. **Lock fields are remote-authoritative in the result merge.** The five keys `lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until` and `lock_keys` are pinned to the on-disk values: when the on-disk file carries the key, the on-disk value wins verbatim and a differing incoming value is reported as a guard decision; when the on-disk file does not carry the key, an incoming value is dropped (absent from the merged map) and reported as a guard decision; an incoming `lock_keys` list is never unioned with the on-disk list — the on-disk list is kept verbatim. The merge never produces a lock state assembled from two sides, and the result PATCH carries no `lock_*` key.
3. **Other controller write paths never write lock fields.** `update-frontmatter` drops any `lock_*` key from the command's updates before building the PATCH and logs `event=lock_field_dropped`; `increment-frontmatter` naming a `lock_*` field is refused with a plain error (failure result, nothing written); `complete-task` and the scanner `trigger_count` reset preserve the file's existing lock fields unchanged; `create-task` strips any `lock_*` key from the command frontmatter and logs `event=lock_field_dropped`; the planning-retry retry write changes only `planning_retry_count`, `phase`, `task_identifier` and `target_vault`, and the escalation write changes only `phase`, `assignee`, `previous_assignee` and `target_vault` — both preserve lock fields.
4. **Pre-effect lock check before the planning-retry escalation.** With `LOCK_ENABLED=true`, after the gate has read the task (`current`) and decided the escalation is due, and before the escalation write or the COMMENT, the controller calls `GET /api/v1/tasks/{current.ID}/lock` on vault-api (the real-fetch check, 15 s timeout). Locked (`lock_id` non-empty and (`lock_valid_until` unparseable or `lock_valid_until + 120 s >= now` on the controller's clock)) → write nothing and post nothing, log `event=lock_check_skipped task=<current.ID> lock_id=<id>`, count `agent_controller_lock_check_total{result="locked"}`, return handled. Check error (`503`, timeout, transport error, `404`, unexpected status) → write nothing and post nothing, log `event=lock_check_failed task=<current.ID> err=<...>`, count `{result="error"}`, return handled (fail closed). Free or expired → perform the escalation write and the COMMENT as today, count `{result="free"}`. The task stays in `planning` when suppressed, so the next failed result re-enters the gate; the `exhausted` metric increments only when the escalation write lands.
5. **Observability.** The controller counts lock-check outcomes (`agent_controller_lock_check_total{result}` with the closed result set `free`, `locked`, `error`, pre-initialised at 0) and logs the two events above with the task identifier.
6. **No lock take or release in the controller.** The controller never calls the take or release routes and never writes a lock field; the lock's holder is always an executor.

## Constraints

- No new runtime dependency; the lock check client lives in `pkg/lock`, uses `net/http` with the gateway headers `X-Gateway-Secret` / `X-Gateway-Initator` (the misspelling is load-bearing), and its timeout is injectable (the timeout test uses a short value; the default is 15 s). The contract is `GET /api/v1/tasks/{id}/lock` with those headers.
- Errors are wrapped with `github.com/bborbe/errors`; logging uses the repository's existing `glog` style with `event=` tokens; timestamps come from the injected `libtime.CurrentDateTimeGetter`; new Prometheus series are pre-initialised in `init()`.
- New unit and integration tests use Ginkgo v2 / Gomega with Counterfeiter mocks.
- With `LOCK_ENABLED=false` every existing controller test suite's assertions pass unchanged; constructor call sites are updated mechanically where the new dependency is added.
- Rollout order: the controller image ships with `LOCK_ENABLED=false`; the flag is turned on together with vault-api's `--lock-enabled`, because a check against a vault-api with the lock off answers 404 and would fail closed on every escalation.
- No cluster change; the rollout is a separate task.
- The controller's vault-api URL and gateway secret are the existing `VAULT_API_URL` and `GATEWAY_SECRET`; no new secret surface.

## Files Touched

New files:

- `pkg/lock/client.go` — the vault-api lock check client and the live-lock predicate (`S = 2 minutes`), tests, Counterfeiter mock.
- `pkg/result/result_writer_lock_test.go`, `pkg/command/planning_retry_lock_test.go`, `pkg/scanner/vault_scanner_lock_test.go`, and lock tests for the command executors (`pkg/command/task_update_frontmatter_executor_lock_test.go`, `pkg/command/task_increment_frontmatter_executor_lock_test.go`, `pkg/command/task_complete_task_executor_lock_test.go`, `pkg/command/task_create_task_executor_lock_test.go` — or extend the existing `*_test.go` files).

Modified files:

- `pkg/result/result_writer.go` — the lock-field guard list and its application in `MergeFrontmatter`.
- `pkg/command/planning_retry.go` — the pre-effect lock check before the escalation write and `PostComment`.
- `pkg/command/task_update_frontmatter_executor.go` — drop `lock_*` keys from the command updates.
- `pkg/command/task_increment_frontmatter_executor.go` — refuse a `lock_*` field.
- `pkg/command/task_complete_task_executor.go`, `pkg/command/task_create_task_executor.go` — lock-field preservation and create stripping.
- `main.go` — `LOCK_ENABLED` flag and lock client wiring.
- `pkg/factory/factory.go` — lock check client into the planning-retry gate.
- `pkg/metrics/metrics.go` — `agent_controller_lock_check_total` and its pre-initialised result set.
- `docs/controller-design.md` — lock-field ownership row in the Frontmatter Merge table and the pre-effect check section.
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
| Task locked live when the planning-retry escalation is due | no escalation write and no COMMENT; task stays in `planning` | `event=lock_check_skipped`; `agent_controller_lock_check_total{result="locked"}` | controller vs executor holding the lock | the lock holder's result re-enters the gate; after the lock ends the next failed result escalates | reversible |
| Lock check answers `503`/timeout/unreachable/`404`/unexpected status | no escalation write and no COMMENT (fail closed); task stays in `planning` | `event=lock_check_failed`; `agent_controller_lock_check_total{result="error"}` | n/a | the next failed result re-enters the gate; fix the vault-api/gateway path | reversible |
| Task has no lock or an expired lock | escalation write and COMMENT as today | `agent_controller_lock_check_total{result="free"}` | n/a | none needed | n/a |
| Non-empty `lock_id` with unparseable `lock_valid_until` | treated as live; escalation and COMMENT suppressed | `event=lock_check_skipped` | clock/format drift | fix the lock value; fail closed is the safe direction | reversible |
| Crash between the escalation write and the COMMENT | escalation write landed, COMMENT not posted; the next result sees `retry 3/3:` and does not repost | on-disk `retry 3/3:` marker; `planning_retry_count` | partial progress | manual — operator inspects the task file and re-runs the gate after removing the `retry 3/3:` marker if a repost is wanted | partial |
| GitHub rate limiting (`429`) on the COMMENT | COMMENT failed; escalation write stays; logged by the existing poster path | existing `planning-retry: github COMMENT post failed` warning | n/a | next escalation attempt / operator | reversible |
| `LOCK_ENABLED` left false | no check call; behaviour unchanged | no check request recorded | n/a | turn the flag on together with vault-api's lock-enabled | n/a |

## Security / Abuse Cases

- The controller never writes a lock field; every write path pins or preserves the on-disk values.
- The lock check is a read (`GET`) only; the controller holds no lock and never takes or releases one.
- The gateway secret is sent only as the `X-Gateway-Secret` header and is never logged.
- The lock-check URL is built from the configured `VAULT_API_URL` and the task identifier, never from task content.
- A failed check fails closed (no escalation write, no COMMENT), so an unreachable vault-api cannot produce an outside effect on a task whose lock state is unknown.

## Suggested Decomposition

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | `pkg/lock` check client and live-lock predicate, tests, mock (unit building block) | 5 | — | — |
| 2 | Result merge lock-field guard and tests | 2, 6 | 1 | — |
| 3 | Frontmatter command / complete / create / scanner lock-field preservation and command refusal | 3, 6 | 2 | 2 |
| 4 | Pre-effect lock check before the planning-retry escalation, flag and wiring, metric | 1, 4, 5 | 3, 4 | 1 |
| 5 | Docs, CHANGELOG, `make precommit` sweep | — | 5, 6 | 1–4 |

DB6 (no lock take or release in the controller) is enforced across prompts 1–3: the only lock client built is the read-only check client.

## Alternatives Considered

- **Gate only the COMMENT and keep the escalation write.** Rejected: the escalation write plants the `retry 3/3:` marker, after which the gate never posts the comment — a suppressed comment would be lost permanently. Checking before the write keeps the escalation retryable on the next failed result.
- **Gate the frontmatter escalation write on the lock too without the check-first ordering.** Same as above: the record would be lost or the comment lost; the check-first ordering resolves both.
- **Have the controller take a lock for its own comment.** Rejected: the controller is not a job holder and has no `lock_id`; its check is read-only and asks only whether the task is locked live.
- **Check the lock only from the vault-api index (no real fetch).** Rejected: the index lags up to 30 s, so a lock taken seconds ago could be missing and a stale escalation comment would post; the design requires the real-fetch check.
- **Default the check on.** Rejected as a rollout risk: a controller checking a vault-api whose lock calls are off gets 404 and fails closed on every escalation; the flag is turned on with vault-api's `--lock-enabled`.
- **Reuse the existing vault-api client for the check.** It would save a client, but the spec keeps the lock contract in `pkg/lock` so the lock rule has one home; the contract is the route and the gateway headers either way.

## Do-Nothing Option

The controller's result merge keeps accepting the agent's spawn-time snapshot for every field, so a result write can overwrite or clear the live lock fields or combine two lock states, breaking the remote-as-referee rule the design rests on. The planning-retry escalation can post a COMMENT on a task another cluster is actively running. The task-file lock would have no safe writer besides the lock path, and the goal's SC2 (no task runs twice) stays exposed to a controller write racing a lock commit.
