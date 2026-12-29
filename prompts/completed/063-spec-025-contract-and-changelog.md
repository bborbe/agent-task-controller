---
status: completed
spec: [025-unstarted-queue-metrics]
summary: 'Added the ## Unstarted Queue Metrics cross-repo contract section to docs/controller-design.md and extended the existing ## Unreleased section in CHANGELOG.md with one feat: bullet naming the three series; no Go files changed.'
execution_id: 04bd733b-cf19-5634-bd5d-88547f460074-exec-063-spec-025-contract-and-changelog
dark-factory-version: dev
created: "2026-12-29T02:15:00Z"
queued: "2026-12-29T02:03:26Z"
started: "2026-12-29T02:03:27Z"
completed: "2026-12-29T02:06:44Z"
branch: dark-factory/unstarted-queue-metrics
task: 04bd733b-cf19-5634-bd5d-88547f460074
---

# Write the unstarted queue metrics contract and changelog entry

<summary>

- The controller design document gains an Unstarted Queue Metrics section naming the three series and their three labels.
- The section defines unstarted — open, with `queued_at` set and no job started — and states the same open set the sibling metrics sections use.
- It states that the depth is the count of unstarted records per `(stage, assignee)` pair, that the oldest age is the maximum age measured from `queued_at`, and that time to drain is depth times 3600 divided by completions in the trailing 3600 seconds.
- It states the `+Inf` case, the in-memory completion rule, the pair-deletion rule, the single-writer rule and the existing 5-minute cadence.
- It records that the dashboard and alert rules live in another repository and that a change to the contract is a cross-repo change.
- The changelog gains an Unreleased section with one feature bullet naming the new series.
- Documentation only: no Go file changes and no behaviour change.

</summary>

<objective>

Write the cross-repository metric contract into `docs/controller-design.md` as a new `## Unstarted Queue Metrics` section, and record the change in `CHANGELOG.md` under a new `## Unreleased` section with one `feat:` bullet naming the three series (spec 025, Desired Behavior 8, AC 17 and AC 18).

</objective>

<context>

This repo has no root `CLAUDE.md`; the global YOLO container `CLAUDE.md` (already in your context) governs project conventions.

Read the spec: `specs/in-progress/025-unstarted-queue-metrics.md` — Desired Behavior 8, Acceptance Criteria 17 and 18, Constraints ("The contract lives in the design doc", "Frozen metric names", "Frozen label names and sources", "Frozen window", "Frozen unstarted definition"), Assumptions, and the "Suggested Decomposition" table (this prompt is row 4).

DEPENDENCY — prompts 1, 2 and 3 must have shipped before this prompt runs, because this prompt documents what they built rather than what was intended. Verify first:

```bash
grep -n 'Name: "agent_controller_unstarted_tasks"' pkg/metrics/metrics.go
grep -n 'Name: "agent_controller_unstarted_oldest_age_seconds"' pkg/metrics/metrics.go
grep -n 'Name: "agent_controller_unstarted_time_to_drain_seconds"' pkg/metrics/metrics.go
grep -n 'func (v \*vaultScanner) publishUnstartedQueueCounts' pkg/scanner/unstarted_queue.go
grep -n 'unstartedCompletionWindow' pkg/scanner/unstarted_queue.go
```

Expect all five lines. If any check fails, STOP and report `status: failed` with message `"unstarted queue metrics not yet deployed (prompts 1-3)"` — do not document behaviour that did not ship.

Read these files before writing anything:

- `docs/controller-design.md` — the `## Task Age Metrics` and `## Open Task Census` sections in full. They are the model for the new section: a one-paragraph statement that the series are **levels** rather than counters, a `| Series | Labels | Meaning |` table, a paragraph defining the population and the label-value source, a paragraph on the empty and broken cases, a paragraph on recompute and the single-writer rule, and a closing sentence saying the dashboard and alert live in `bborbe/nuke` and that a change to the contract needs its own spec. Note the heading order: `## Task Age Metrics`, then `## Open Task Census`, then `## Capped-Idle Sweep`, then `## What the Controller Does NOT Do`.
- `pkg/metrics/metrics.go` — the `UnstartedTasks`, `UnstartedOldestAgeSeconds` and `UnstartedTimeToDrainSeconds` variables and their doc comments (prompt 1), so the prose matches the code exactly.
- `pkg/scanner/unstarted_queue.go` — `unstartedFromMap`, `queuedAtOf`, `jobStarted`, `publishUnstartedQueueCounts`, `pruneUnstartedCompletions`, `unstartedTimeToDrain` (prompts 2 and 3), so the prose describes the shipped definition, empty-label rule, deletion rule, window and arithmetic and no more.
- `pkg/scanner/metrics_pass.go` — `recomputeVaultMetrics`, `metricsTally.add` and the completion observation (prompts 2 and 3), so the cadence, single-writer and completion sentences are accurate.
- `CHANGELOG.md` — the preamble (the title, blank, the Keep a Changelog sentence, the semver sentence, blank) followed immediately by `## v0.40.1`. There is currently **no** `## Unreleased` section; you create it.
- `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md` — `## Unreleased` placement, the required conventional prefix, bullet style, and the anti-patterns (never use the prompt filename as an entry, never describe what you verified, never write a bare `- fix: fix bug`).
- `/home/node/.claude/plugins/marketplaces/coding/docs/documentation-guide.md` — prose style for the doc edit.

Environment facts that shape this prompt:

- Do NOT run `kubectl*`, `docker`, `make build`, `make buca`, `gh`, or any deploy command. The `bborbe/nuke` image bump, the dashboard panel, the alert rules and the dev/prod/sun applies belong to separate subtasks.
- Do NOT commit. dark-factory owns git.
- The container's `.git` may be masked; do not rely on any `git` command for verification — use the filesystem greps below instead.

</context>

<requirements>

This prompt changes exactly two files: `docs/controller-design.md` and `CHANGELOG.md`. No Go file is created, edited or deleted.

1. **Add `## Unstarted Queue Metrics` to `docs/controller-design.md`.** Place it immediately after the `## Open Task Census` section and immediately before `## Capped-Idle Sweep`, so the metrics sections sit together. The heading must be exactly `## Unstarted Queue Metrics` at the start of the line (a checker greps `^## Unstarted Queue Metrics`).

   The section body — everything from that heading to the next `## ` heading — must contain each of these fixed strings, spelled exactly (a checker runs `grep -cF` for each and expects ≥ 1). Write each as **plain text**: do not put markdown backticks, bold markers or line breaks inside a multi-word fixed string.

   - `agent_controller_unstarted_tasks`
   - `agent_controller_unstarted_oldest_age_seconds`
   - `agent_controller_unstarted_time_to_drain_seconds`
   - `vault`, `stage`, `assignee` (each as the label name; a table row or a sentence satisfies this)
   - `queued_at`
   - `job_started_at`
   - `level`
   - `single writer`
   - `+Inf`
   - `3600 seconds`
   - `non-terminal in the previous pass and terminal in this pass`
   - `neither completed, aborted nor hold`
   - `empty label value`
   - `disappears from the exposition`
   - `recomputeVaultMetrics`
   - `task_identifier`
   - `5-minute`

   Write the section in the shape of `## Open Task Census`. It must state, in prose and not only in a table:

   - The three series are `agent_controller_unstarted_tasks` (depth), `agent_controller_unstarted_oldest_age_seconds` (oldest age in seconds) and `agent_controller_unstarted_time_to_drain_seconds` (seconds to drain), each with exactly three labels — `vault`, `stage` and `assignee` — and each reports a per-`(stage, assignee)` value for this controller's own vault. Include three `| Series | Labels | Meaning |` table rows, one per series.
   - All three are **levels**, not counters: the metrics pass recomputes them from scratch on every pass and sets each pair's value, so two passes over an unchanged board publish the same values.
   - **Unstarted** is open (status neither completed, aborted nor hold — the same open set the two sibling sections use), `queued_at` present and non-empty, and `job_started_at` absent, empty or whitespace-only. A held record is not unstarted. A record failing any clause is not counted in any of the three series.
   - `vault` is the controller's own configured `VAULT_NAME`, passed through verbatim; the vault-api display name is not applied. `stage` and `assignee` are the record's own frontmatter values passed through verbatim; a missing or non-string value is published as an **empty label value** and the record is still counted — no normalisation, no sentinel and no filtering.
   - **Depth** is the number of unstarted records in the pair. **Oldest age** is the maximum over the pair's unstarted records of the pass clock minus `queued_at`, truncated to whole seconds and clamped at 0 when `queued_at` lies in the future; a `queued_at` parses as RFC3339 or as date-only `YYYY-MM-DD` read as midnight UTC. A present but unparseable `queued_at` contributes to depth but to no age; a pair whose unstarted records all have an unparseable `queued_at` publishes an oldest age of 0. One clock read is taken per pass.
   - **Time to drain** is depth × 3600 ÷ the number of completions observed in the trailing **3600 seconds** for the pair. When depth is greater than 0 and no completion was observed in the trailing window, the value is **+Inf**.
   - **Completion** is defined with the exact statement: "A completion is a record non-terminal in the previous pass and terminal in this pass." A record terminal in both passes, open in both passes, or on hold in the previous pass is not a completion; a record that moves to hold is not a completion. A record is matched across passes by its `task_identifier` when non-empty, falling back to its vault-relative path. Completions are kept in memory only and do not survive a restart; a record renamed between passes with the same `task_identifier` still counts as one completion.
   - A pair that no longer has an unstarted record **disappears from the exposition** entirely rather than lingering at 0; the deletion is scoped to this controller's own `vault` value, so a second controller's series are never touched, and a blanket reset is explicitly rejected.
   - A file that cannot be read, carries no frontmatter, or will not deduplicate or unmarshal is skipped silently and counted in no pair. A failed listing writes nothing: the previous values stay, no completion is recorded and the previous-pass state is not updated.
   - **Recompute.** All three series are published from the existing single metrics pass (`recomputeVaultMetrics`) that the existing 5-minute metrics ticker already drives — no new ticker, no second listing and no second read of any task file. The recompute remains read-only: no pull, no scan, no vault write. The series are written by that pass only (**single writer**): the scan cycle, `RunCycle` and the start-up index build never write them.
   - The dashboard panel and the alert rules live in `bborbe/nuke`; this section is the contract they consume. A change to a name, a label, the unstarted definition or the window is a cross-repo change and needs its own spec that updates this section in the same change.

   Do not claim the dashboard or alerts exist in this repo, and do not describe the deploy.

2. **Add `## Unreleased` to `CHANGELOG.md`.** Insert it immediately after the frozen preamble (the Keep a Changelog / SemVer lines and their trailing blank line) and immediately before `## v0.40.1`. Do not modify the preamble and do not renumber or edit any existing version section.

   Under it, write exactly one bullet, in the repository's established style — a conventional prefix, a bold summary sentence, then the specifics:

   ```
   - feat: **unstarted queue metrics: the controller now publishes `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds` and `agent_controller_unstarted_time_to_drain_seconds`, each labelled `vault`, `stage` and `assignee`.** ...
   ```

   The bullet must name `agent_controller_unstarted_tasks` and `agent_controller_unstarted_time_to_drain_seconds` (and should name the oldest-age series too); a checker greps the `## Unreleased` … `## v` range for the names. State in one or two sentences: the depth counts unstarted records (open, `queued_at` set, no job started) per `(stage, assignee)` pair; the oldest age is the maximum age from `queued_at`; time to drain is depth × 3600 ÷ completions in the trailing 3600 seconds, `+Inf` when none were observed; completions are observed across passes in memory and do not survive a restart; a pair that empties is deleted from the exposition scoped to the controller's own vault; and all three ride the existing 5-minute metrics pass with no new ticker or listing.

   Do not add a second bullet for the docs change, do not describe what you verified, and do not use the prompt filename as the entry.

3. **Change nothing else.** No Go file, no Makefile, no `.dark-factory.yaml`, no spec file. If a `.go` file turns out to need a change to make this prompt's claims true, STOP and report `status: failed` — the contract documents shipped behaviour, it does not fix it.

</requirements>

<constraints>

- **The contract lives in the design doc.** `docs/controller-design.md` § Unstarted Queue Metrics is the cross-repo contract `bborbe/nuke` consumes. A change to any name, label, definition or the window is a cross-repo change and needs its own spec that updates that section in the same change.
- **Frozen metric names:** `agent_controller_unstarted_tasks`, `agent_controller_unstarted_oldest_age_seconds`, `agent_controller_unstarted_time_to_drain_seconds` — the section and the changelog must spell them exactly.
- **Frozen label names:** `vault`, `stage`, `assignee`.
- **Frozen window:** 3600 seconds, a package constant, not configuration.
- **Frozen unstarted definition:** open (`status` neither `completed`, `aborted` nor `hold`), `queued_at` present and non-empty, `job_started_at` absent, empty or whitespace-only.
- **No release tag.** The `## Unreleased` bullet is in scope because it is this repo's convention; the repo's own releaser turns it into a version on master. Do not add or edit a version heading.
- Do NOT commit — dark-factory handles git.

</constraints>

<verification>

Run from the repository root:

```bash
# the section exists at the right level
grep -n '^## Unstarted Queue Metrics' docs/controller-design.md

# the section sits between the census and the capped-idle sweep
grep -n '^## Open Task Census\|^## Unstarted Queue Metrics\|^## Capped-Idle Sweep' docs/controller-design.md

# every fixed string is present inside the section body
awk '/^## Unstarted Queue Metrics/{f=1;next} /^## /{f=0} f' docs/controller-design.md > /tmp/unstarted-section.txt
grep -cF 'agent_controller_unstarted_tasks' /tmp/unstarted-section.txt
grep -cF 'agent_controller_unstarted_oldest_age_seconds' /tmp/unstarted-section.txt
grep -cF 'agent_controller_unstarted_time_to_drain_seconds' /tmp/unstarted-section.txt
grep -cF 'vault' /tmp/unstarted-section.txt
grep -cF 'stage' /tmp/unstarted-section.txt
grep -cF 'assignee' /tmp/unstarted-section.txt
grep -cF 'queued_at' /tmp/unstarted-section.txt
grep -cF 'job_started_at' /tmp/unstarted-section.txt
grep -c 'level' /tmp/unstarted-section.txt
grep -cF 'single writer' /tmp/unstarted-section.txt
grep -cF '+Inf' /tmp/unstarted-section.txt
grep -cF '3600 seconds' /tmp/unstarted-section.txt
grep -cF 'non-terminal in the previous pass and terminal in this pass' /tmp/unstarted-section.txt
grep -cF 'neither completed, aborted nor hold' /tmp/unstarted-section.txt
grep -cF 'empty label value' /tmp/unstarted-section.txt
grep -cF 'disappears from the exposition' /tmp/unstarted-section.txt
grep -cF 'recomputeVaultMetrics' /tmp/unstarted-section.txt
grep -cF 'task_identifier' /tmp/unstarted-section.txt
grep -cF '5-minute' /tmp/unstarted-section.txt

# the changelog section, its bullet and its release prefix
grep -n '^## Unreleased' CHANGELOG.md
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_tasks'
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_oldest_age_seconds'
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c 'agent_controller_unstarted_time_to_drain_seconds'
sed -n '/^## Unreleased/,/^## v/p' CHANGELOG.md | grep -c '^- feat: '

# Unreleased is the first version heading in the changelog
grep -n '^## ' CHANGELOG.md | head -1

# docs only: confirm no Go file changed
find . -name '*.go' -newer docs/controller-design.md -not -path './vendor/*' | head
```

Expected: the heading grep prints one line; the three heading line numbers are in ascending order (Open Task Census < Unstarted Queue Metrics < Capped-Idle Sweep); every `grep -c` / `grep -cF` in the section block prints ≥ 1; the `## Unreleased` grep prints one line, the changelog range greps print ≥ 1 and the `^- feat: ` count is `1`; the first `^## ` line in `CHANGELOG.md` is `## Unreleased`; the `find` prints nothing newer than the doc you just wrote (if it lists a file, you edited Go code and must revert it).

This prompt changes no Go file, so do **not** run `make precommit` or `make test` — the spec's whole-repo gate (AC 1 and AC 19) is satisfied by the earlier prompts' runs. If you did touch a Go file, revert it rather than running the gate.

</verification>
