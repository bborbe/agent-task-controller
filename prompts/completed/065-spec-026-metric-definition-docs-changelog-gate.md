---
status: completed
spec: [026-start-rate-time-to-drain]
summary: Updated the time-to-drain metric definition and Help string, the controller design doc's Unstarted Queue Metrics contract, and the CHANGELOG Unreleased bullet to describe the start-rate divisor; make test and make precommit both exit 0.
execution_id: e7b20da8-8a8c-507a-b074-b61e999fc152-exec-065-spec-026-metric-definition-docs-changelog-gate
dark-factory-version: dev
created: "2027-01-01T17:35:00Z"
queued: "2027-01-01T16:38:22Z"
started: "2027-01-01T16:44:12Z"
completed: "2027-01-01T16:47:40Z"
branch: dark-factory/start-rate-time-to-drain
task: e7b20da8-8a8c-507a-b074-b61e999fc152
---

# Update the time-to-drain metric definition, design doc contract and changelog

<summary>

- The time-to-drain metric's published description and its source documentation now state the start-rate divisor and no longer mention completions.
- The design document's unstarted queue metrics section now describes the start-rate formula, the start definition, the previous-pass pair attribution, the 3600-second window and the positive-infinity case.
- The stale completion paragraph in that section is replaced by a start paragraph, and the empty-pairs paragraph says no start is recorded on a failed listing.
- The changelog records the change under an Unreleased section with one feature bullet naming the metric and the start-rate divisor.
- No behaviour changes: only the metric's documentation strings, the design document and the changelog are edited.
- The full repository gate runs once at the end, covering compilation of every constructor call site, the whole test suite, formatting, lint and license checks.

</summary>

<objective>

Update the `agent_controller_unstarted_time_to_drain_seconds` metric definition (its `Help:` line and the comment block above the variable), the `docs/controller-design.md` § Unstarted Queue Metrics contract and the `CHANGELOG.md` `## Unreleased` section to describe the start-rate contract, then run the full repository gate (spec 026, Desired Behavior 6, AC 1, AC 7–AC 11).

</objective>

<context>

This repo has no root `CLAUDE.md`; the global YOLO container `CLAUDE.md` (already in your context) governs project conventions.

Read the spec: `specs/in-progress/026-start-rate-time-to-drain.md` — Summary, Goal, Desired Behavior 6, Acceptance Criteria 1 and 7–11, Constraints, Verification, and the "Suggested Decomposition" table (this prompt is rows 2 and 3).

DEPENDENCY — prompt 1 (`prompts/1-spec-026-start-rate-tracking.md`) must have shipped before this prompt runs, because this prompt documents the shipped behaviour. Verify first:

```bash
grep -n 'unstartedStartWindow\|pruneUnstartedStarts' pkg/scanner/unstarted_queue.go
! grep -rq 'unstartedCompletion' --include='*.go' pkg/scanner/
```

Expect the first grep to print both symbols and the absence check to succeed. If either fails, STOP and report `status: failed` with message `"start-rate tracking not yet deployed (prompt 1)"` — do not document behaviour that did not ship.

Read these files before writing anything:

- `pkg/metrics/metrics.go` — the `UnstartedTimeToDrainSeconds` variable and its doc comment (the text to rewrite), plus `UnstartedTasks` and `UnstartedOldestAgeSeconds` for doc-comment style. Note the `Name:` line and the `[]string{"vault", "stage", "assignee"}` label list are frozen.
- `docs/controller-design.md` — the `## Unstarted Queue Metrics` section in full (it runs from that heading to `## Capped-Idle Sweep`), and the sibling `## Task Age Metrics` and `## Open Task Census` sections for prose style.
- `CHANGELOG.md` — the preamble (title, blank, Keep a Changelog sentence, SemVer sentence, blank) followed immediately by `## v0.41.1`. There is currently **no** `## Unreleased` section; you create it.
- `pkg/scanner/unstarted_queue.go` and `pkg/scanner/metrics_pass.go` — the shipped start-tracking implementation from prompt 1, so the prose describes what shipped and no more.
- `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md` — `## Unreleased` placement, the required conventional prefix, bullet style and anti-patterns (never use the prompt filename as an entry, never describe what you verified, never write a bare `- fix: fix bug`).
- `/home/node/.claude/plugins/marketplaces/coding/docs/documentation-guide.md` — prose style for the doc edit.
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md` — GoDoc comment style.

Environment facts that shape this prompt:

- The execution container's `.git` is masked. Do NOT run any `git` command anywhere in this prompt — a failed `git` command reads as a pass. Use the filesystem checks in `<verification>`.
- Do NOT run `kubectl*`, `docker`, `make build`, `make buca`, `gh`, or any deploy command. The dashboard panel text, the `AgentQueueStuck` alert rule text, the image pin bumps, the nuke/sun applies and the re-probe belong to the vault task's other steps.
- Pass `ROOTDIR=/workspace` on every `make` call (with no working `.git` the default `ROOTDIR` is empty).
- Do NOT commit. dark-factory owns git.

</context>

<requirements>

This prompt edits exactly three files: `pkg/metrics/metrics.go` (only the `UnstartedTimeToDrainSeconds` doc comment and `Help:` string), `docs/controller-design.md` (only the `## Unstarted Queue Metrics` section) and `CHANGELOG.md` (only the new `## Unreleased` section). No scanner code, no test, no Makefile, no `.dark-factory.yaml`, no spec file.

1. **Rewrite the `UnstartedTimeToDrainSeconds` definition in `pkg/metrics/metrics.go`.** Replace the doc comment above `var UnstartedTimeToDrainSeconds` and its `Help:` string with the start-rate contract. Keep the `var` name, the `Name: "agent_controller_unstarted_time_to_drain_seconds"` line, the `promauto.NewGaugeVec` shape and the `[]string{"vault", "stage", "assignee"}` label list byte-identical.

   The comment block must state, in prose:

   - The value is the pair's unstarted depth times 3600 divided by the number of **starts** observed in the trailing 3600-second window; when no start was observed in that window it is `+Inf`. Start history is in memory only and does not survive a restart.
   - A **start** is a record that was unstarted in the previous successful metrics pass (open — status neither completed, aborted nor hold — with `queued_at` present and non-empty and `job_started_at` absent, empty or whitespace-only) and carries a non-empty `job_started_at` in this pass. A record terminal in both passes, a record unstarted in both passes and a record that moves to hold are not starts; a record unstarted in the previous pass and terminal with `job_started_at` set in this pass is one start.
   - A start is attributed to the `(stage, assignee)` pair the record was unstarted in (the previous pass's pair), not the pair it carries when the start is observed. A record is matched across passes by its `task_identifier` when non-empty, falling back to its vault-relative path.
   - A pair that empties disappears from the exposition, deleted scoped to this controller's own vault label. A failed listing writes nothing: the previous values stay, no start is recorded and the previous-pass state is not updated.

   The `Help:` line must literally contain `starts in the trailing hour`. Use this exact line:

   ```go
   		Help: "Time in seconds to drain the unstarted queue per (stage, assignee) pair, by vault: depth * 3600 / starts in the trailing hour, or +Inf when none.",
   ```

   The comment block and the `Help:` line must contain **no** occurrence of the word `completion` (any case) — the AC probe runs `grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go` and requires `starts in the trailing hour` present and `completions` (case-insensitive) absent. Keep the comment block directly above the `var` and no longer than 20 lines so the whole block stays inside the 25-line lookback window (`grep -B25` counts the `var` and `prometheus.GaugeOpts{` lines too). The tail of the preceding `UnstartedOldestAgeSeconds` comment sits inside that window too; it contains no `completion` word today, so do not add one there either. Do NOT touch `ScanCyclesTotal`'s comment (`"counts scan cycle completions"`, unrelated and outside the window) or any other metric, the `Metrics` interface, `defaultMetrics` or `init()`.

2. **Rewrite the `## Unstarted Queue Metrics` section in `docs/controller-design.md`.** Keep the heading, the three-series table's first two rows, the **Unstarted** paragraph, the label-source paragraph, the **Depth** / **Oldest age** paragraph, the **Recompute** paragraph and the closing `bborbe/nuke` cross-repo sentence unchanged. Change only the time-to-drain contract:

   - Table row for `agent_controller_unstarted_time_to_drain_seconds`: its meaning becomes "Time in seconds to drain the unstarted queue of each (stage, assignee) pair for this controller's own vault: depth × 3600 ÷ starts observed in the trailing 3600 seconds." Keep the series name and the three labels exactly.
   - **Time to drain** paragraph: depth × 3600 ÷ the number of starts observed in the trailing 3600 seconds for the pair. When depth is greater than 0 and no start was observed in the trailing window, the value is +Inf.
   - Replace the **Completion.** paragraph with a **Start.** paragraph: a start is a record unstarted in the previous pass (open — status neither completed, aborted nor hold — with `queued_at` present and non-empty and `job_started_at` absent, empty or whitespace-only) that carries a non-empty `job_started_at` in this pass. A record terminal in both passes, a record unstarted in both passes, or a record that moves to hold is not a start; a record unstarted in the previous pass and terminal with `job_started_at` set in this pass is one start. A record is matched across passes by its `task_identifier` when non-empty, falling back to its vault-relative path, so a record renamed between passes with the same `task_identifier` still counts as one start. The start is attributed to the `(stage, assignee)` pair the record was unstarted in (the previous pass's pair), not the pair it carries when the start is observed. Starts are kept in memory only and do not survive a restart.
   - **Empty pairs** paragraph: change "no completion is recorded" to "no start is recorded"; keep the rest of the paragraph.
   - The section body must contain each of these fixed strings literally (a checker runs `grep -cF` for each and expects ≥ 1): `starts`, `start rate`, `unstarted in the previous pass`, `job_started_at`, `3600 seconds`, `+Inf`, `depth × 3600` (the multiplication sign is U+00D7 `×`, the same character already used in the section). Write `start rate` with a space, and use the exact phrase `unstarted in the previous pass`.
   - The section body must contain **no** occurrence of `completion` in any case (`grep -ci 'completion'` on the section body must print `0`). In particular do not write "replacing the completion definition" or keep any word derived from `completion` in the section; the word `completed` (as in "status neither completed, aborted nor hold") is fine and must stay.

3. **Add `## Unreleased` to `CHANGELOG.md`.** Insert it immediately after the frozen preamble and immediately before `## v0.41.1`. Do not modify the preamble, do not renumber or edit any existing version section, and do not create a second `## Unreleased`.

   Under it write exactly one bullet in the repository's established style — a conventional prefix, a bold summary sentence, then the specifics:

   ```
   - feat: **unstarted time to drain now divides by the start rate: `agent_controller_unstarted_time_to_drain_seconds` is depth × 3600 ÷ starts observed in the trailing hour.** ...
   ```

   The bullet must name `agent_controller_unstarted_time_to_drain_seconds` and the start rate (the phrase `start rate`), and state in one or two sentences: the divisor changed from completions to starts observed in the trailing 3600 seconds; a start is a record unstarted in the previous pass carrying a non-empty `job_started_at`, attributed to the previous-pass `(stage, assignee)` pair; the value is `+Inf` when depth > 0 and no start was observed in the trailing hour. Do not add a second bullet for the docs change, do not describe what you verified, and do not use the prompt filename as the entry.

4. **Run the full repository gate once at the end.** From the repo root run `ROOTDIR=/workspace make test` and `ROOTDIR=/workspace make precommit`; both must exit 0 (AC 1, AC 10, AC 11). `make precommit` runs `ensure format generate test check addlicense` (`Makefile.precommit:5`) — `generate` deletes and regenerates `mocks/`, so a stale fake fails the build, and `test` is the full suite, including the unchanged existing specs `pkg/scanner/unstarted_queue_internal_test.go`, `pkg/scanner/metrics_pass_internal_test.go` and `pkg/metrics/metrics_test.go`. `check` also runs `vulncheck osv-scanner trivy`, which query external vulnerability databases; a failure there is a database or dependency finding, not evidence against this change — report it verbatim and do not edit `.trivyignore` or `VULNCHECK_IGNORE` to make it pass. If `make precommit` exits non-zero for a real failure, fix it, re-run only the failing target, and report `"status":"failed"` unless the final `make precommit` exits 0.

5. **Self-check before finishing.** Re-run every command in `<verification>` and confirm each expected result; walk AC 7, AC 8 and AC 9 against the change: the metric probe shows `starts in the trailing hour` and no `completion`; the design-doc section shows all seven fixed strings and `0` completion lines; the changelog `## Unreleased` bullet names the series and the start rate.

</requirements>

<constraints>

- **The contract lives in the design doc.** `docs/controller-design.md` § Unstarted Queue Metrics is the cross-repo contract the nuke repo consumes; a change to the meaning of the value (completions → starts) updates that section in the same change.
- **Frozen metric name, labels and type:** `agent_controller_unstarted_time_to_drain_seconds{vault, stage, assignee}`, a gauge. The dashboard query and the `AgentQueueStuck` alert expression in the nuke repo read it unchanged.
- **Frozen window:** the trailing window is a package constant of 3600 seconds. No environment variable, flag, chart value or other configuration surface sets it or disables the series.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent or empty.
- **One series, one formula** — do not document or keep the completion-based figure as a second series.
- **The dashboard panel text, the `AgentQueueStuck` alert rule text, the image pin bumps, the nuke/sun applies, the post-deploy re-verification and the 2027-02-01 re-probe are out of scope** — they belong to the vault task's other steps.
- **No configuration knob** — no enable/disable flag, no window setting. `main.go` is untouched.
- **Existing behaviour untouched:** the task-age series, the open-task census, the stuck-planning gauge, the scan cycle, the identifier index, the capped-idle sweep and the escalation paths are unchanged.
- **No release tag.** The `## Unreleased` bullet is in scope because it is this repo's convention; the repo's own releaser turns it into a version on master. Do not add or edit a version heading.
- **Single Go module; `make precommit` runs from the repo root.**
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.

</constraints>

<verification>

Run from the repository root:

```bash
# AC 7 — the metric definition probe: Help says starts, no completion in the window
grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go
grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go | grep -cF 'starts in the trailing hour'
! grep -A3 -B25 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go | grep -qi 'completion'

# AC 8 — the design-doc section carries the start-rate contract and no completion wording
sed -n '/^## Unstarted Queue Metrics/,/^## /p' docs/controller-design.md > /tmp/spec026-section.txt
grep -cF 'starts' /tmp/spec026-section.txt
grep -cF 'start rate' /tmp/spec026-section.txt
grep -cF 'unstarted in the previous pass' /tmp/spec026-section.txt
grep -cF 'job_started_at' /tmp/spec026-section.txt
grep -cF '3600 seconds' /tmp/spec026-section.txt
grep -cF '+Inf' /tmp/spec026-section.txt
grep -cF 'depth × 3600' /tmp/spec026-section.txt
grep -ci 'completion' /tmp/spec026-section.txt || true

# AC 9 — the changelog Unreleased bullet names the series and the start rate
grep -n '^## Unreleased' CHANGELOG.md
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_time_to_drain_seconds'
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -ci 'start rate'
grep -n '^## ' CHANGELOG.md | head -1

# AC 1, AC 10, AC 11 — the full gate
ROOTDIR=/workspace make test
ROOTDIR=/workspace make precommit
```

Expected: the metric probe prints `starts in the trailing hour` once and the absence check succeeds; each of the seven section greps prints ≥ 1; the `grep -ci 'completion'` line prints `0`; the `## Unreleased` grep prints one line, the series grep prints ≥ 1, the `start rate` grep prints ≥ 1, and the first `^## ` line in `CHANGELOG.md` is `## Unreleased`; `make test` and `make precommit` both exit 0.

Note on exit codes: `grep -c` exits 1 when the count is 0, which is why the completion count is written with `|| true` (it prints `0` on a correct file and the line still succeeds); the absence check is written as `! grep -q` rather than `grep -c` for the same reason.

</verification>
