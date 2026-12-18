---
status: completed
summary: Made trigger_count increments idempotent per (job, task) via the trigger_count_job marker written atomically with the bump, guarded in MergeFrontmatter, tested, documented, and bumped bborbe/agent to v0.154.0.
execution_id: agent-task-controller-increment-job-exec-054-increment-trigger-count-idempotent-per-job
dark-factory-version: v0.201.4
created: "2026-12-18T09:30:00Z"
queued: "2026-12-18T10:18:06Z"
started: "2026-12-18T10:44:14Z"
completed: "2026-12-18T10:51:39Z"
---

# Make a trigger-count increment idempotent per task and Job

<summary>
- A second trigger-count bump for the same task and Job no longer counts twice.
- The controller remembers the Job of the last counted bump on the task itself.
- The Job name arrives on the increment command; a command without one behaves exactly as before.
- When the bump is skipped, the trigger-cap escalation is skipped with it.
- The bump and the Job marker land in one write, so a retry cannot double-count.
- A regression test drives two increments with the same Job name and asserts one increment.

</summary>

<objective>
Make a `trigger_count` increment idempotent per `(job, task)` in the increment-frontmatter executor so two executors publishing a synthetic failure for the same failed Job charge one increment between them instead of two.
</objective>

<context>
Read `docs/controller-design.md` (the `"increment-frontmatter"` flow, the ownership-guard table and the `Single writer for trigger_count` paragraph) and `README.md` for project conventions — this repository has no `CLAUDE.md`.

Read `pkg/command/task_increment_frontmatter_executor.go` — the whole file: `NewIncrementFrontmatterExecutor`, `buildIncrementPatch`, `triggerCapEscalation` and `writeTriggerCapEscalation`. `buildIncrementPatch` computes `newVal := intFromFrontmatter(fm, cmd.Field) + cmd.Delta`, builds the patch map and the trigger-cap escalation; the executor closure calls `writeTriggerCapEscalation` then `client.PatchTask(ctx, task.ID, patch)`.

Read `pkg/command/task_increment_frontmatter_executor_test.go` — the existing test harness (`buildCmdObj`, `parseFrontmatter`, `writeTaskFile`; `newFSTaskClient` lives in `pkg/command/vaultapi_fake_test.go`) and the existing increment and escalation cases. Follow its Ginkgo v2 / Gomega style.

Read `pkg/result/result_writer.go` — `controllerOwnedFields` (beside `trigger_count`, `trigger_scope`, `max_triggers`) and its comment; `MergeFrontmatter` lets an incoming agent result value win for keys not in that list.

Read `go.mod` — the module depends on `github.com/bborbe/agent` (currently `v0.150.0`). Release **`v0.154.0`** of `github.com/bborbe/agent` carries both things this change needs: the optional `JobName string` field (`json:"jobName,omitempty"`) on `task.IncrementFrontmatterCommand` (`github.com/bborbe/agent/command/task`) and the `trigger_count_job` key admitted in the task-PATCH allowlist (`lib.TaskPatchFieldAdmitted("trigger_count_job") == true` — `taskPipelineFields` in `bborbe/agent/agent_task-patch-fields.go`). Without the allowlist entry vault-api's task PATCH refuses the whole request with `400 unknown_field field=trigger_count_job`, and the in-repo fake (`patchFSTask`) does not validate keys, so the unit tests would pass while production dropped the write.

Why: when a Job fails with its task already gone from an executor's in-memory store, every executor watching the namespace publishes a synthetic failure for the same Job, and each sends its own `trigger_count` increment — two executors took a prototype vehicle from 1 to 3 against a cap of 3. This executor is the single serialized writer that reads the task and PATCHes it, so the `(job, task)` check belongs here.
</context>

<requirements>
1. In `pkg/command/task_increment_frontmatter_executor.go`:
   - In `buildIncrementPatch`, when `cmd.Field == "trigger_count"`, `cmd.JobName != ""` and the task's frontmatter already records `trigger_count_job` equal to `cmd.JobName`, return an empty patch and no escalation (the increment is a duplicate for this task and Job). Check it before computing the cap escalation so a skipped duplicate cannot re-escalate; the empty patch also skips the `target_vault` heal-on-write below — that is intended, the heal runs on the first non-duplicate write.
   - When `cmd.JobName != ""` and it is not a duplicate, add `trigger_count_job: cmd.JobName` to the same patch map as the incremented field (only when `cmd.Field == "trigger_count"`), so the increment and the marker land in one atomic PATCH.
   - When `cmd.JobName == ""`, the patch and escalation are exactly as today — no marker is written, nothing is skipped.
   - In the executor closure, skip the `client.PatchTask` call when the patch is empty (a duplicate skip), and return nil with the `success` outcome counted (a duplicate is a no-op, not an error). Keep the existing escalation path and the existing metric calls for the non-skip path.
   - Add `trigger_count_job` to `controllerOwnedFields` in `pkg/result/result_writer.go` so the result-path `MergeFrontmatter` pins the on-disk marker against a stale spawn-time snapshot echo (the same rule that protects `trigger_count`), and add a guard case in `pkg/result/result_writer_guard_test.go`.
2. Add regression tests in `pkg/command/task_increment_frontmatter_executor_test.go` (Ginkgo v2 / Gomega, matching the file's existing harness):
   - a task whose frontmatter has `trigger_count: 1` and `max_triggers: 3`; execute two `IncrementFrontmatterCommand`s with `Field: "trigger_count"`, `Delta: 1` and the same `JobName: "job-abc"`; assert the task's `trigger_count` is `2` (not `3`), `trigger_count_job` is `"job-abc"`, no `## Trigger Cap Escalation` section was added, and `fakeVault.PatchTaskCallCount()` is `1` (the duplicate skipped the PATCH);
   - a second case starting from the same task shape (`trigger_count: 1`, `max_triggers: 3`) that runs a `job-abc` increment then a `job-def` increment, asserting `trigger_count` becomes `3` and the escalation fires (the existing cap behaviour is unchanged for a new Job);
   - a case with `JobName: ""` (empty) starting below the cap (e.g. `trigger_count: 0`, `max_triggers: 3`), asserting two increments still count twice and no `trigger_count_job` key is written;
   - a boundary-contract assertion that the new key is admitted by the vault API's task-PATCH allowlist: `Expect(lib.TaskPatchFieldAdmitted("trigger_count_job")).To(BeTrue())` — the in-repo fake (`patchFSTask`) does not validate keys, so this is the only check that fails fast if the pinned `bborbe/agent` release lacks the allowlist entry.
3. Add a `## Unreleased` bullet to `CHANGELOG.md` naming the `(job, task)` idempotent `trigger_count` bump and the `trigger_count_job` marker. If the section does not exist, create it directly above the newest `## vX.Y.Z` header — never rename or edit a released section.
4. Update `docs/controller-design.md`: the `Payload:` line at ~line 218 (add `JobName`), the `"increment-frontmatter"` flow (the duplicate `trigger_count_job` skip and the marker write in the same patch), the ownership-guard table (a `trigger_count_job` row), and the `Single writer for trigger_count` paragraph — stating explicitly whether `trigger_count_job` survives the trigger-scope reset (`task_update_frontmatter_executor.go`, writes `trigger_count: 1`) and the scanner's Empty-to-Named Reset (`vault_scanner.go`, writes `trigger_count: 0`), and that the update-frontmatter guard does not pin the marker (only `MergeFrontmatter` does).
5. Bump `github.com/bborbe/agent` in `go.mod` to `v0.154.0`: run `go get github.com/bborbe/agent@v0.154.0` then `go mod tidy` AFTER the code referencing `cmd.JobName` is written, not before. Confirm `go doc github.com/bborbe/agent/command/task.IncrementFrontmatterCommand` shows the `JobName` field.
6. Before finishing, re-run `<verification>` and confirm every command passes; walk each requirement above against the change.
</requirements>

<constraints>
- Do NOT commit, push, tag or release. Leave the working tree for the caller.
- Do NOT change the behaviour of a command with an empty `JobName` — the spawn increment and every legacy producer leave it empty.
- Do NOT move the increment or the marker into a separate command; both stay in the one PATCH that `buildIncrementPatch` produces.
- Do NOT edit `pkg/command/task_update_frontmatter_executor.go` or the `## Trigger Cap Escalation` body writer.
- Tests use Ginkgo v2 / Gomega, matching the existing test files.
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — must pass.
</verification>
