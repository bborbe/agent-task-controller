---
status: completed
spec: [024-task-file-lock]
summary: Pinned the five task-file lock fields to their on-disk values across the result merge, update/increment/create executors, with preservation tests for complete-task, scanner reset, and planning-retry writers.
execution_id: 4e5a0b13-d062-5e53-ae80-34ad74e5c9aa-exec-057-spec-024-lock-field-authority
dark-factory-version: dev
created: "2026-12-24T00:20:00Z"
queued: "2026-12-24T08:43:42Z"
started: "2026-12-24T09:01:10Z"
completed: "2026-12-24T09:18:09Z"
---

# Keep the lock fields remote-authoritative in every controller write

<summary>
- The result merge keeps a task file's lock fields exactly as they are on disk and never lets an agent payload set, change, remove or combine them.
- A command that names a lock field is dropped from the update, refused on increment, and stripped on create.
- Complete-task, the scanner reset and the planning-retry writes leave the lock fields untouched.
- The five lock keys are declared once and reused by the command executors.
- Existing merge and command behaviour is unchanged when no lock field is present.

</summary>

<objective>
Pin the five lock fields (`lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until`, `lock_keys`) to their on-disk values in every controller write path: the result merge keeps them verbatim, and the field-level commands, create, complete and scanner writers never write them; add preservation tests for the remaining writers.
</objective>

<context>
Read these files in full before changing anything:

- `pkg/result/result_writer.go` — `MergeFrontmatter`, `controllerOwnedFields`, `operatorOwnedFields`, `operatorPinnedFields`, `applyOperatorPinnedFields`, `GuardDecision`, `FrontmatterValueEqual`, `HealTargetVault`, `ClearCurrentJobIfTerminal`, `WriteResult`.
- `pkg/command/task_update_frontmatter_executor.go` — `buildUpdatePatch`, called from `applyUpdate` (the `cdb.CommandObjectExecutorTxFunc` closure in `NewUpdateFrontmatterExecutor` calls `applyUpdate`; `cmd.Updates` and `cmd.TaskIdentifier` are on `cmd` in both).
- `pkg/command/task_increment_frontmatter_executor.go` — `buildIncrementPatch`, called from the `cdb.CommandObjectExecutorTxFunc` closure in `NewIncrementFrontmatterExecutor`.
- `pkg/command/task_create_task_executor.go` — `postCreate`, `validateCreateTaskFrontmatter`.
- `pkg/command/task_complete_task_executor.go` — `closeTask` and `buildCompletePatch` (the patch sets `status`/`phase`/`completed_date`/`processed_at`/`recovery_sha`/`target_vault`).
- `pkg/command/planning_retry.go` — `PlanningRetryGate.Handle`, `buildRetryChange`, `buildEscalationChange` (the named fields they change; read only, no change expected).
- `pkg/scanner/vault_scanner.go` — `writeCounterReset` (the `trigger_count: 0` PATCH).
- `pkg/result/result_writer_test.go`, `pkg/command/task_update_frontmatter_executor_test.go`, `pkg/command/task_increment_frontmatter_executor_test.go`, `pkg/command/task_create_task_executor_test.go`, `pkg/command/planning_retry_test.go`, `pkg/scanner/vault_scanner_internal_test.go` — the existing test harnesses (suites are external `*_test` packages; `pkg/command/export_test.go` and `pkg/result/export_test.go` are internal, as are the scanner's `*_internal_test.go` files).
- `docs/controller-design.md` — the Frontmatter Merge ownership table (follow its row convention; prompt 3 updates it).

Coding-plugin guides (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md` — Ginkgo v2 / Gomega conventions
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-glog-guide.md` — `event=` key=value log style and V-levels
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-mocking-guide.md` — counterfeiter directive and fake usage
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md` — `errors.Wrapf` / `errors.Errorf` style
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-licensing-guide.md` — the BSD header every new file carries

Verified facts (do not re-derive):
- The five lock keys are `lock_cluster`, `lock_job`, `lock_id`, `lock_valid_until`, `lock_keys`.
- `MergeFrontmatter(existing, incoming lib.TaskFrontmatter) (lib.TaskFrontmatter, []GuardDecision)`; `GuardDecision{Field string, Kept any, Rejected any}`; a discarded incoming value is reported as a decision.
- `lib.TaskPatchFieldAdmitted` does not admit any `lock_*` key, so the result PATCH omits them; the merge pin is still the protection (a future API admitting them keeps the on-disk value).
- `buildUpdatePatch(updates lib.TaskFrontmatter, frontmatter map[string]any, vaultName string, humans result.HumanAssignees)` builds the patch by diffing a merged copy against the task as read.
- `buildIncrementPatch(cmd task.IncrementFrontmatterCommand, frontmatter map[string]any, vaultName string)` returns the patch for `cmd.Field` and the cap escalation.
- `postCreate(ctx, client vaultapi.Client, cmd task.CreateCommand, title, vaultName string)` copies `cmd.Frontmatter` into `fm` with `maps.Copy`.
- `writeCounterReset` patches `map[string]any{"trigger_count": 0}` through `v.client.PatchTask`.
- The planning-retry retry write changes `planning_retry_count`, `phase`, `task_identifier`, `target_vault`; the escalation write changes `phase`, `assignee`, `previous_assignee`, `target_vault`.
- `buildRetryChange`/`buildEscalationChange` are unexported methods on the unexported `*planningRetryGate`; the external `command_test` package reaches them only through `PlanningRetryGate.Handle` (as `planning_retry_test.go` does). `writeCounterReset` is unexported on the unexported `*vaultScanner`; the scanner's internal test package (`vault_scanner_internal_test.go`, `package scanner`) reaches it. `buildResultModifyFn` is unexported; `WriteResult` is the exported path the existing result tests use.
- `pkg/command` and `pkg/result` have no glog capture helper today; the scanner's `captureGlogWarnings` (`pkg/scanner/vault_scanner_internal_test.go`) is the repo's pattern (glog `logtostderr` + `os.Stderr` redirect).
- `pkg/scanner/capped_idle.go` (`changedFields` diff) and `pkg/command/supersede_typed.go` (named fields) write frontmatter and preserve lock fields by construction.
</context>

<requirements>
1. **Export the lock-field list from `pkg/result`.** Add the unexported `var lockFields = []string{"lock_cluster","lock_job","lock_id","lock_valid_until","lock_keys"}` and the exported `func IsLockField(key string) bool` (a small loop over `lockFields`).

2. **Guard the result merge in `pkg/result/result_writer.go`.** In `MergeFrontmatter`, after the existing guards (`applyOperatorPinnedFields`, `applyOperatorOwnedFields`, `applyAccumulatedCounters`), apply the lock-field pin:
   - for each key in `lockFields`: when the on-disk file carries the key, `merged[key] = diskValue` verbatim and a differing incoming value is appended to `decisions` (`GuardDecision{Field: key, Kept: diskValue, Rejected: incomingValue}`); when the on-disk file does not carry the key, an incoming value is deleted from `merged` and appended to `decisions` with `Kept: nil`;
   - `lock_keys` is never unioned: the on-disk list is kept verbatim (an incoming list that differs is discarded and reported);
   - equal values produce no decision. Add a small helper `applyLockFields(existing, incoming, merged lib.TaskFrontmatter, decisions []GuardDecision) []GuardDecision` beside `applyOperatorPinnedFields` and follow its shape.

3. **`update-frontmatter` drops lock keys.** In `pkg/command/task_update_frontmatter_executor.go`, strip every key for which `result.IsLockField(key)` is true from `cmd.Updates` before `buildUpdatePatch` runs (in `applyUpdate`, or in the executor closure before it calls `applyUpdate`); for each removed key log `glog.Infof("event=lock_field_dropped task=%s field=%s", cmd.TaskIdentifier, key)`. The remaining updates proceed; when the updates become empty and no body was given, the existing empty-patch skip applies (no PATCH). Do not change `buildUpdatePatch`'s signature.

4. **`increment-frontmatter` refuses lock fields.** In `pkg/command/task_increment_frontmatter_executor.go`, when `result.IsLockField(cmd.Field)`: check before any `client.ReadTask` call (no network on a refused command), log `glog.Infof("event=lock_field_refused task=%s field=%s", cmd.TaskIdentifier, cmd.Field)` and return a plain error (`errors.Errorf(ctx, "increment-frontmatter refuses lock field %q", cmd.Field)`) so the existing handler publishes a Failure result and writes nothing.

5. **`create-task` strips lock keys.** In `pkg/command/task_create_task_executor.go` `postCreate`, after `maps.Copy(fm, cmd.Frontmatter)`, delete every key for which `result.IsLockField(key)` is true from `fm` and log `glog.Infof("event=lock_field_dropped task=%s field=%s", cmd.TaskIdentifier, key)` for each removed key.

6. **Preserve lock fields in the other writers (no behaviour change expected).** Add tests that a file carrying the five lock fields keeps the five fields unchanged after: `complete-task` (through the executor, which calls `closeTask`/`buildCompletePatch`), the scanner `writeCounterReset`, and the planning-retry retry write and escalation write (driven through `PlanningRetryGate.Handle` with a fake vault client, as `planning_retry_test.go` does). Fix any writer that drops or rewrites them. `capped_idle.go` and `supersede_typed.go` preserve lock fields by construction; no change expected.

7. **Tests** — create:
   - `pkg/result/result_writer_lock_test.go` (Ginkgo `Describe("MergeFrontmatter Lock fields", ...)` in the existing result suite; the Describe/It text must contain `Lock` — capital L — so the `-ginkgo.focus='Lock'` verification matches): on-disk lock fields + incoming stale/different lock fields → merged keeps the on-disk values verbatim and reports each discarded field as a guard decision; incoming lock fields with none on disk → absent from the merged map and reported as a guard decision; on-disk lock fields + incoming without lock fields → preserved; an incoming `lock_keys` list that differs → on-disk list kept (never a union); a full result write-back test through `WriteResult` re-reading a file carrying lock fields and writing a payload carrying the spawn-time lock fields → the file on disk keeps the current lock fields; the PATCH body contains no `lock_*` key; a table test over all five keys for `IsLockField` and for the merge pin (a future key addition fails loudly: expose `lockFields` via `pkg/result/export_test.go` and assert its length is 5, so a sixth key fails the table).
   - `pkg/command/task_update_frontmatter_executor_lock_test.go` (or extend the existing test): a command naming `lock_id` (and one per key in a small table) sends a PATCH with no `lock_*` key and logs `event=lock_field_dropped`; the other updates still land; a command whose only update is a lock key sends no PATCH at all (the empty-patch skip) and logs the drop. Neither `pkg/command` nor `pkg/result` has a glog capture helper today — add one to the command suite (mirror `captureGlogWarnings` in `pkg/scanner/vault_scanner_internal_test.go`, routed for `Infof` via `flag.Set("logtostderr","true")` + an `os.Stderr` pipe) and assert the log line; do not fall back to the source grep, which proves only that the string exists, not that the task and field are logged.
   - `pkg/command/task_increment_frontmatter_executor_lock_test.go`: naming `lock_id` returns a plain error (failure result, nothing written) and logs `event=lock_field_refused`.
   - `pkg/command/task_create_task_executor_lock_test.go`: a create command with a `lock_*` key writes a file with no `lock_*` key and logs `event=lock_field_dropped`.
   - `pkg/command/task_complete_task_executor_lock_test.go`: complete-task keeps the five lock fields unchanged.
   - `pkg/command/planning_retry_lock_test.go` (or extend the existing test): the retry and escalation writes driven through `PlanningRetryGate.Handle` keep the five lock fields unchanged.
   - `pkg/scanner/vault_scanner_lock_internal_test.go` (package `scanner`, internal, following `vault_scanner_internal_test.go`): `writeCounterReset` keeps the five lock fields unchanged.
   - Every new spec's `Describe`/`It` text must contain `Lock` (capital L) so `-ginkgo.focus='Lock'` runs it.

8. Before finishing, re-run `<verification>` and walk requirements 1-7 against the diff. Keep statement coverage of the changed functions at ≥80% for new code.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass; `ROOTDIR=/workspace make precommit` must exit 0.
- No lock-field guard is gated by `LOCK_ENABLED`: the guard is always active and inert when no `lock_*` key exists in either the on-disk file or the incoming payload; existing tests carry no lock fields and stay green.
- The merge never combines two lock states: `lock_keys` is never unioned; the on-disk list is kept verbatim.
- The result PATCH carries no `lock_*` key (`lib.TaskPatchFieldAdmitted` does not admit them).
- Errors wrapped with `github.com/bborbe/errors`; `glog` `event=` style; Ginkgo/Gomega v2; Counterfeiter fakes where the existing tests use them; never hand-edit `mocks/`.
- No new runtime dependency.
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — exits 0.
- `go test ./pkg/result/ -v -args -ginkgo.focus='Lock' > /tmp/lockresult.out 2>&1; grep -q 'SUCCESS!' /tmp/lockresult.out && grep -q 'Ran [1-9]' /tmp/lockresult.out` — every new spec's Describe/It text must contain `Lock` (capital L).
- `go test ./pkg/command/ -v -args -ginkgo.focus='Lock' > /tmp/lockcommand.out 2>&1; grep -q 'SUCCESS!' /tmp/lockcommand.out && grep -q 'Ran [1-9]' /tmp/lockcommand.out` — every new spec's Describe/It text must contain `Lock` (capital L).
- `go test ./pkg/scanner/ -v -args -ginkgo.focus='Lock' > /tmp/lockscanner.out 2>&1; grep -q 'SUCCESS!' /tmp/lockscanner.out && grep -q 'Ran [1-9]' /tmp/lockscanner.out` — every new spec's Describe/It text must contain `Lock` (capital L).
- `go test ./pkg/result ./pkg/command -v -args -ginkgo.focus='Merge' > /tmp/lockmerge.out 2>&1; grep -q 'SUCCESS!' /tmp/lockmerge.out` — the existing merge suites pass.
- `grep -n 'lock_cluster' pkg/result/result_writer.go` — the guard list is declared.
- `grep -rn --exclude='*_test.go' 'event=lock_field_dropped' pkg/command/` — the drop log exists in the update/create executors.
- `grep -rn --exclude='*_test.go' 'event=lock_field_refused' pkg/command/` — the refusal log exists in the increment executor.
- `grep -rnE 'lock_(cluster|job|id|valid_until|keys)' pkg/ --include='*.go' | grep -v '_test.go'` — matches only the guard list in `pkg/result/result_writer.go`, the check client in `pkg/lock/`, and read/log lines in `pkg/command/`; no write payload builder sets a `lock_*` key.
</verification>
