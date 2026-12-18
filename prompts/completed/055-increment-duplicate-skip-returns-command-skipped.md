---
status: completed
summary: Duplicate (job, task) trigger_count increments now return an error wrapping cdb.ErrCommandObjectSkipped without patching or counting a success, with tests, design-doc update, and changelog entry.
execution_id: agent-task-controller-increment-job-exec-055-increment-duplicate-skip-returns-command-skipped
dark-factory-version: v0.201.4
created: "2026-12-18T12:10:00Z"
queued: "2026-12-18T11:17:45Z"
started: "2026-12-18T11:21:04Z"
completed: "2026-12-18T11:29:29Z"
---

# Return the CQRS skipped error on a duplicate trigger-count increment

<summary>
- A duplicate trigger-count increment now reports itself as a skipped command.
- No spurious success result is published for a no-op duplicate.
- The success metric no longer counts a skipped duplicate.
- Tests pin the skipped error and the marker edge cases around the skip.
- The increment, its marker and the cap escalation are unchanged for real writes.

</summary>

<objective>
Make the duplicate `(job, task)` `trigger_count` increment return an error wrapping `cdb.ErrCommandObjectSkipped` instead of nil, so a skipped duplicate does not publish a spurious success result or count as a success.
</objective>

<context>
Read `docs/controller-design.md` (the `"increment-frontmatter"` flow and the `trigger_count_job` row) and `README.md` for project conventions.

Read `pkg/command/task_increment_frontmatter_executor.go` — `NewIncrementFrontmatterExecutor` and `buildIncrementPatch`. The duplicate path returns an empty patch from `buildIncrementPatch`; the closure then skips `client.PatchTask`, increments `m.FrontmatterCommandsTotal("increment-frontmatter", "success")` and returns `nil, nil, nil`. `frontmatterCommandVaultMismatch` in `pkg/command/task_update_frontmatter_executor.go` (same package) shows the repo's rule for a non-retryable skip: return an error wrapping `cdb.ErrCommandObjectSkipped`, never nil (a nil return with `SendResultEnabled` publishes a spurious `Success` result on the shared `agent-task-v1-result` topic).

Read `pkg/command/task_increment_frontmatter_executor_test.go` — the existing increment and duplicate tests (`newFSTaskClient` lives in `pkg/command/vaultapi_fake_test.go`), the `buildCmdObj` helper, and how other tests assert `cdb.ErrCommandObjectSkipped` (search the package's `*_test.go` for `ErrCommandObjectSkipped`). Follow the existing Ginkgo v2 / Gomega style.

Why: a duplicate `(job, task)` increment is an idempotent no-op, not a successful write. The reviewer flagged the nil return as a Must Fix (`go-cqrs/skipped-not-nil-for-non-retryable`).
</context>

<requirements>
1. In `pkg/command/task_increment_frontmatter_executor.go`, in the executor closure right after `patch, escalation := buildIncrementPatch(cmd, task.Frontmatter, vaultName)`:
   - when `len(patch) == 0`, return `nil, nil, errors.Wrapf(ctx, cdb.ErrCommandObjectSkipped, "duplicate %s increment for task %s job %s", cmd.Field, cmd.TaskIdentifier, cmd.JobName)` without calling `client.PatchTask` and without incrementing the `"success"` outcome (a duplicate is a skip, not a success). Keep the existing escalation/PATCH/success path unchanged for a non-empty patch.
2. In `pkg/command/task_increment_frontmatter_executor_test.go`:
   - update the existing duplicate-skip case ("counts one increment when two commands carry the same JobName") so the first call returns nil and the second (duplicate) call returns an error satisfying `errors.Is(err, cdb.ErrCommandObjectSkipped)` — split the loop's assertion rather than expecting nil on both iterations — and assert `fakeVault.PatchTaskCallCount()` is still 1 and that `testutil.ToFloat64(metrics.FrontmatterCommandsTotal.WithLabelValues("increment-frontmatter", "success"))` increased by exactly 1 across the two calls (only the first, non-duplicate write counts);
   - add a case where the command is for a different `Field` (e.g. `retry_count`) with `JobName` set (same value as the task's `trigger_count_job`): it must still write no `trigger_count_job` marker and must not be skipped by the `trigger_count_job` check;
   - add a case with `Delta != 1` (e.g. `Delta: 2`) and `JobName` set: it writes `trigger_count_job` and adds the delta once, and a repeat for the same Job is skipped;
   - add a case showing the marker survives a trigger-scope reset: first run an increment with `JobName: "job-abc"` so the executor records `trigger_count_job`; then drive the real update-frontmatter executor (`command.NewUpdateFrontmatterExecutor(fakeVault, "openclaw", libtime.NewCurrentDateTime(), metrics.New(), nil, nil)`, pattern in `pkg/command/task_update_frontmatter_executor_test.go`) with an `UpdateFrontmatterCommand` carrying `Updates: {"trigger_scope": "execution:", "trigger_count": 1}` — do NOT hand-write the task file; then re-run the increment with `JobName: "job-abc"` and assert it returns an error satisfying `errors.Is(err, cdb.ErrCommandObjectSkipped)`;
   - add a case where the task already carries `trigger_count_job: "job-abc"` and the command has `JobName: "job-def"`: the increment runs, `trigger_count` rises by `Delta`, and `trigger_count_job` becomes `"job-def"`.
3. Update `docs/controller-design.md`'s `"increment-frontmatter"` flow to match the new behaviour:
   - replace `  │     │     trigger_count_job == JobName → empty patch, no escalation, no PATCH (counted success)` with `  │     │     trigger_count_job == JobName → empty patch, no escalation, no PATCH, no success counter, return an error wrapping ErrCommandObjectSkipped (never nil — nil would publish a spurious Success result)`;
   - replace `  ├── PatchTask(task.ID, patch) — skipped when the patch is empty; one field-level request,` with `  ├── PatchTask(task.ID, patch) — one field-level request,` (the duplicate returns before reaching it).
   Then add a `## Unreleased` bullet to `CHANGELOG.md` (append to the existing section if present) noting the duplicate `trigger_count` increment now returns `cdb.ErrCommandObjectSkipped` instead of a success.
4. Before finishing, re-run `<verification>` and confirm every command passes; walk each requirement above against the change.
</requirements>

<constraints>
- Do NOT commit, push, tag or release. Leave the working tree for the caller.
- Do NOT change the empty-`JobName` behaviour or the increment/escalation semantics for a non-duplicate command.
- Do NOT change any other executor.
- Tests use Ginkgo v2 / Gomega, matching the existing test files.
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — must pass. A failure in `vulncheck` / `osv-scanner` / `trivy` is a vulnerability-database or dependency finding, not evidence against this change.
</verification>
