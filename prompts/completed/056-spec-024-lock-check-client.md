---
status: completed
spec: [024-task-file-lock]
summary: Added pkg/lock vault-api lock check client with sentinels, live-lock predicate, tests, generated FakeLockClient, and CHANGELOG entry.
execution_id: 4e5a0b13-d062-5e53-ae80-34ad74e5c9aa-exec-056-spec-024-lock-check-client
dark-factory-version: dev
created: "2026-12-24T00:20:00Z"
queued: "2026-12-24T08:43:11Z"
started: "2026-12-24T08:55:05Z"
completed: "2026-12-24T09:01:09Z"
---

# Add the vault-api lock check client

<summary>
- The controller can read a task's lock from vault-api's real-fetch check endpoint.
- The check returns the lock id, the lock's end time and the job that holds it.
- A lock is live while its end time plus the two-minute margin is in the future; a missing or unparseable end time counts as live.
- Any upstream failure is an error, never "free" or "taken".
- A test server proves each status and the live predicate; nothing is wired yet.

</summary>

<objective>
Add `pkg/lock` with the vault-api lock check client, the live-lock predicate (`S = 2 minutes`) and their tests, plus the Counterfeiter fake. The planning-retry gate, the result writer, the command executors and `main.go` stay untouched in this prompt; the next prompts wire it.
</objective>

<context>
Read these files in full before changing anything:

- `pkg/vaultapi/client.go` — `Client`, `NewClient`, `requestTimeout`, `do` (gateway headers, body read inside the request), `Task`, `PatchTask`, `ReadTask`. Copy the HTTP pattern: the gateway header pair is `X-Gateway-Secret` / `X-Gateway-Initator` (the misspelling is load-bearing), the initiator is `agent-task-controller`.
- `pkg/prcomment/pr_commenter.go` — the 1 MiB response-body cap pattern (`maxResponseBodyBytes`).
- Later-prompt files (do not edit here; read only if you need wiring context): `pkg/metrics/metrics.go`, `pkg/command/planning_retry.go`, `pkg/result/result_writer.go`.

Coding-plugin guides (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md` — Ginkgo v2 / Gomega conventions
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-glog-guide.md` — `event=` key=value log style and V-levels
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-mocking-guide.md` — counterfeiter directive and fake usage
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md` — `errors.Wrapf` / `errors.Errorf` style
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-licensing-guide.md` — the BSD header every new file carries

Verified facts (do not re-derive):
- vault-api check: `GET /api/v1/tasks/{id}/lock` with `X-Gateway-Secret` / `X-Gateway-Initator: agent-task-controller`; `200 {"task_id","path","lock_id","lock_valid_until","lock_job","status","phase","head_sha"}` from a real fetch of the served branch; `lock_id` and `lock_job` empty when the task file has no lock; `503` on any upstream failure or unexpected answer; `404` unknown task; `400` invalid path. vault-api's check timeout is 10 s, so the controller's client uses 15 s.
- `S` is the 2-minute skew margin (`120 * time.Second`), RFC3339 UTC `lock_valid_until`.
- A lock is live when `lock_id` is non-empty and (`lock_valid_until` is unparseable or `lock_valid_until + 120 s >= now` on the controller's clock); expired when `lock_valid_until + 120 s < now`; free when `lock_id` is empty.
- The controller reads `lock_id`, `lock_valid_until` and `lock_job`; `status` and `phase` are present in the response and ignored by the controller.
- `github.com/bborbe/errors` for wrapping. `pkg/lock` takes `now time.Time` directly (`Live`/`Expired`); the injected `libtime.CurrentDateTimeGetter` clock is used by the later wiring prompt, not here.
</context>

<requirements>
1. **Create `pkg/lock/client.go`** (`package lock`, BSD header copied from a sibling file). Declare:

   ```go
   //go:generate go run github.com/maxbrunsfeld/counterfeiter/v6@v6.12.2 -generate
   //counterfeiter:generate -o ../../mocks/lock_client.go --fake-name FakeLockClient . Client

   // Client is the vault-api lock check contract.
   type Client interface {
   	// Check reads the task's lock from the endpoint that really fetches the
   	// served branch. A failed call is an error, never "free" or "taken".
   	Check(ctx context.Context, taskID string) (*State, error)
   }

   // State is the task file's lock and task state as read from the remote head.
   // The json tags match the check response's snake_case keys; decode the 200
   // body directly into State.
   type State struct {
   	TaskID         string `json:"task_id"`
   	Path           string `json:"path"`
   	LockID         string `json:"lock_id"`
   	LockValidUntil string `json:"lock_valid_until"` // raw RFC3339 as returned; empty when no lock
   	LockJob        string `json:"lock_job"`
   	Status         string `json:"status"`
   	Phase          string `json:"phase"`
   	HeadSHA        string `json:"head_sha"`
   }

   func NewClient(baseURL, gatewaySecret, gatewayInitiator string) Client
   func NewClientWithTimeout(baseURL, gatewaySecret, gatewayInitiator string, timeout time.Duration) Client
   ```

   - URL: `<strings.TrimRight(baseURL, "/")>/api/v1/tasks/<url.PathEscape(taskID)>/lock` (trim a trailing slash as `pkg/vaultapi.NewClient` does).
   - Headers when the secret is non-empty: `X-Gateway-Secret`, `X-Gateway-Initator`.
   - Default timeout 15 s; the timeout is injectable through `NewClientWithTimeout` (the timeout test uses a short value).
   - Sentinels (wrapped with `errors.Wrapf` so `errors.Is` works): `ErrLockUnavailable` (503, timeout, transport error, unparseable body, any unexpected status), `ErrLockNotFound` (404), `ErrLockBadRequest` (400).
   - Read the body inside the per-request context's lifetime (same shape as `pkg/vaultapi/client.go` `do`); read at most 1 MiB + 1 byte (e.g. `io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))`); a body exceeding 1 MiB or otherwise unparseable is `ErrLockUnavailable`. Never echo request headers or the gateway secret in an error string.

2. **Create `pkg/lock/live.go`** — the live-lock predicate:

   ```go
   // SkewMargin is the 2-minute clock margin S from the design.
   const SkewMargin = 120 * time.Second

   // validUntil parses State.LockValidUntil as RFC3339 UTC.
   func (s *State) validUntil() (time.Time, bool)

   // Live reports whether the state carries a live lock: lock_id non-empty and
   // (lock_valid_until unparseable or lock_valid_until + S >= now).
   func Live(state *State, now time.Time) bool

   // Expired reports a lock whose lock_id is non-empty and whose lock_valid_until + S < now.
   func Expired(state *State, now time.Time) bool

   // Free reports a state with no lock (empty lock_id).
   func Free(state *State) bool
   ```

   An unparseable `lock_valid_until` with a non-empty `lock_id` counts as live (fail closed). A nil `*State` is never passed (callers check `err` first); do not add nil handling.

3. **Tests** — create `pkg/lock/lock_suite_test.go` (`package lock_test`, `TestLock`), `pkg/lock/client_test.go`, `pkg/lock/live_test.go` (Ginkgo v2 / Gomega; BSD header on every new `.go` file):
   - `client_test.go`: an `httptest.Server`; 200 with a lock (all fields decoded), 200 with no lock (free), 503 → `ErrLockUnavailable`, 404 → `ErrLockNotFound`, 400 → `ErrLockBadRequest`, a timeout (short injected timeout) → `ErrLockUnavailable`, a transport error (closed server) → `ErrLockUnavailable`, a 200 with a malformed body → `ErrLockUnavailable`, a 200 body exceeding 1 MiB → `ErrLockUnavailable`, an unexpected status (e.g. 500 and 429) → `ErrLockUnavailable`; assert the path `/api/v1/tasks/<id>/lock` (including one taskID with a slash or space, checking `r.URL.EscapedPath()`), the headers `X-Gateway-Secret` and `X-Gateway-Initator: agent-task-controller`, that an empty secret sends neither gateway header, that the request method is `GET`, and that the secret never appears in an error string.
   - `live_test.go`: live (valid future), live (unparseable `lock_valid_until` with `lock_id`), expired (`lock_valid_until + 120 s < now`), free (empty `lock_id`), boundary (`lock_valid_until + 120 s == now` is live).
   - Use an injected clock (`time.Time` values passed directly to `Live`/`Expired`).

4. **Generate the mock**: run `ROOTDIR=/workspace make generate`; confirm `mocks/lock_client.go` exists and exposes `CheckCallCount()`, `CheckArgsForCall(int)`, `CheckReturns(...)`.

5. Do **not** modify `pkg/command/planning_retry.go`, `pkg/command/task_result_executor.go`, `pkg/result/result_writer.go`, `pkg/command/task_*_executor.go`, `main.go` or `pkg/factory/factory.go` in this prompt.

6. Before finishing, re-run `<verification>` and walk requirements 1-5 against the diff. Keep `pkg/lock` statement coverage at ≥80% (per `/home/node/.claude/plugins/marketplaces/coding/docs/definition-of-done.md`); every status-mapping and predicate branch has a test.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass; `ROOTDIR=/workspace make precommit` must exit 0.
- No new runtime dependency; `pkg/lock` uses `net/http`, stdlib `time` and the existing `github.com/bborbe/errors` only.
- Errors wrapped with `github.com/bborbe/errors`; `glog` `event=` style; new Prometheus series pre-initialised in `init()` if any is added (none in this prompt); Ginkgo/Gomega v2; Counterfeiter fake in `mocks/`; never hand-edit `mocks/`.
- Never log, echo or include the gateway secret in an error string.
- The check is a read-only `GET`; the controller never takes or releases a lock.
- Constants: `SkewMargin = 120 * time.Second`; default check timeout 15 s; not configuration.
</constraints>

<verification>
- `ROOTDIR=/workspace make precommit` — exits 0.
- `go test ./pkg/lock/... -v > /tmp/lockcheck.out 2>&1; grep -q 'SUCCESS!' /tmp/lockcheck.out && grep -q 'Ran [1-9]' /tmp/lockcheck.out`
- `test -f mocks/lock_client.go` — the generated fake exists.
- `grep -n 'func (fake \*FakeLockClient) CheckCallCount' mocks/lock_client.go` — the generated accessor is present.
- `grep -n 'SkewMargin' pkg/lock/live.go` — the margin is declared.
- `grep -n 'X-Gateway-Initator' pkg/lock/client.go` — the misspelled header is sent.
- `grep -n 'go:generate' pkg/lock/client.go` — the counterfeiter generate line is present.
</verification>
