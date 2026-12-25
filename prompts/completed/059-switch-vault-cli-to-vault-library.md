---
status: completed
summary: Switched all vault domain imports from github.com/bborbe/vault-cli/pkg/domain to github.com/bborbe/vault/pkg/domain, bumped github.com/bborbe/agent to v0.159.1 (dropping vault-cli from go.mod/go.sum), and added the Unreleased changelog entry.
execution_id: agent-task-controller-vault-library-exec-059-switch-vault-cli-to-vault-library
dark-factory-version: v0.201.8
created: "2026-12-25T22:00:32Z"
queued: "2026-12-25T22:00:32Z"
started: "2026-12-25T22:03:40Z"
completed: "2026-12-25T22:08:22Z"
---

# Switch vault-cli imports to github.com/bborbe/vault

<summary>
- The agent-task-controller code takes its shared vault types from the standalone vault library instead of the vault command-line tool
- The dependency on the agent library is bumped to the release that uses the shared vault library
- No source file imports the vault command-line tool's packages any more
- The dependency list names the new library and drops the old one
- Runtime behavior is unchanged and the existing test suite still passes
- A changelog entry records the switch
</summary>

<objective>
Move agent-task-controller's dependency on the vault domain types from the CLI module `github.com/bborbe/vault-cli` to the shared library `github.com/bborbe/vault`, and bump `github.com/bborbe/agent` to the release that uses the library, so it no longer depends on the CLI as a library.
</objective>

<context>
This repository has no root `CLAUDE.md` and no `docs/dod.md` — do not rely on either. Read the coding plugin docs at `/home/node/.claude/plugins/marketplaces/coding/docs/`: `changelog-guide.md` (Unreleased placement and the required conventional prefix) and `go-precommit.md`.
`github.com/bborbe/vault-cli/pkg/domain` (v0.203.1) and `github.com/bborbe/vault/pkg/domain` (v0.7.0) are NOT type aliases: each defines its own named types, and `TaskPhase` and `TaskStatus` are distinct types in the two modules. The files this repo uses (`task_phase.go`, `task_status.go`, `task.go`, `content.go`) are identical copies in both modules; other files in the package have diverged, which is irrelevant here because the repo uses only the task-related types and constants. The exported API now carries `vault/pkg/domain` types.
`github.com/bborbe/agent` is at v0.154.0, which still requires `vault-cli`; the target `v0.159.1` is the release that uses `github.com/bborbe/vault`. Bumping agent to v0.159.1 and switching this repo's import together keeps the domain types identical and lets `go mod tidy` drop `vault-cli` completely.
`go.mod` currently requires `github.com/bborbe/vault-cli v0.203.1` and `github.com/bborbe/agent v0.154.0`; the target releases are `github.com/bborbe/vault v0.7.0` and `github.com/bborbe/agent v0.159.1`.
</context>

<requirements>
1. In every Go file that imports `github.com/bborbe/vault-cli/pkg/domain`, replace the import path with `github.com/bborbe/vault/pkg/domain` (keep any existing import alias). The files are:
   - pkg/command/planning_retry.go
   - pkg/command/task_frontmatter_sequence_test.go
   - pkg/redrive/redrive_sweep.go
   - pkg/result/cap_status.go
   - pkg/result/result_writer.go
   - pkg/scanner/vault_scanner_test.go
   - pkg/vaultapi/client.go
2. Run `go get github.com/bborbe/vault@v0.7.0 github.com/bborbe/agent@v0.159.1` and then `go mod tidy`, so `go.mod` requires `github.com/bborbe/vault v0.7.0` and `github.com/bborbe/agent v0.159.1` and no longer names `github.com/bborbe/vault-cli`. The agent bump also raises shared transitive dependencies (e.g. `bborbe/*`, `ginkgo`/`gomega`, `golang.org/x/*`, `getsentry/sentry-go`, `google/pprof`) in `go.mod`/`go.sum`; that is expected — do not pin them back.
3. Add a `## Unreleased` section directly below the `# Changelog` preamble and above the newest `## vX.Y.Z` header (currently `## v0.39.2`) in `CHANGELOG.md`, with one bullet:
   `- refactor: switch vault domain types from github.com/bborbe/vault-cli/pkg/domain to github.com/bborbe/vault/pkg/domain and bump github.com/bborbe/agent to v0.159.1`
4. Before finishing, re-run the <verification> commands and confirm they pass; walk each summary bullet against the change. No new test is required: this is an import-path and dependency swap with no new behavior, and the existing suite (run by `make precommit`'s `test` target) compiles and exercises the new `vault/pkg/domain` types; say so in your final message.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git
- Do NOT change runtime behavior and do NOT add, remove or rename any types or methods — the only code change is the `pkg/domain` import path (the exported API keeps its names and now carries `vault/pkg/domain` types; that is expected)
- Do NOT bump the version or create a tag
- Keep the pre-existing `replace` directive (`k8s.io/kube-openapi => k8s.io/kube-openapi v0.0.0-20261014044854-ca3452a79603`) and the pre-existing `exclude` block in `go.mod` — they predate this change; do not remove them
- Do NOT run `go mod vendor`
- Do NOT hand-edit `go.mod` or `go.sum`; let `go get` and `go mod tidy` write them
- Do NOT touch any file other than the Go imports, `go.mod`, `go.sum`, and `CHANGELOG.md`
- Existing tests must still pass
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — must pass.
- `! grep -rq 'github.com/bborbe/vault-cli' --include='*.go' .` — must succeed (no Go import left).
- `! grep -q 'github.com/bborbe/vault-cli' go.mod` — must succeed (module no longer required).
- `! grep -q 'github.com/bborbe/vault-cli' go.sum` — must succeed (go.sum cleaned).
- `grep -q 'github.com/bborbe/vault v0.7.0' go.mod` — must succeed.
- `grep -q 'github.com/bborbe/agent v0.159.1' go.mod` — must succeed.
- `grep -q '^## Unreleased' CHANGELOG.md` — must succeed.
- `awk '/^## /{sec=$0} /vault\/pkg\/domain/{print "sits under: " sec}' CHANGELOG.md` — must print `sits under: ## Unreleased`.
</verification>
