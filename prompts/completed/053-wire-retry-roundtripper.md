---
status: completed
summary: Wrapped the prcomment GitHub client's transport in the shared rate-limit retry round tripper via a new wrapRetryTransport helper, bumped bborbe/http to v1.28.1, added Ginkgo tests and a changelog entry.
execution_id: atc-retry-exec-053-wire-retry-roundtripper
dark-factory-version: v0.198.17
created: "2026-11-28T12:59:44Z"
queued: "2026-11-28T12:59:44Z"
started: "2026-11-28T13:01:15Z"
completed: "2026-11-28T13:06:31Z"
---

<summary>
- The controller's GitHub review-posting client now retries a rate-limit response instead of returning the error
- A 429 or a rate-limiting 403 from api.github.com is retried with the wait the response asks for, up to five times
- A wait longer than one second is deferred, so the caller sees the real rate-limit response promptly
- Each retry emits one log line naming the attempt, the status, the class and the wait
- The vault-api client is not GitHub and stays untouched
</summary>

<objective>
Route the controller's GitHub review-posting client through the shared rate-limit-aware retry transport, so a throttled response delays the post instead of losing it.
</objective>

<context>
Read CLAUDE.md for project conventions.

One GitHub client is built in `main.go` at ~line 165, passed to `prcomment.NewPRCommenter`:

```go
prCommenter := prcomment.NewPRCommenter(
    &http.Client{Timeout: 30 * time.Second},
    githubAPIBaseURL,
    a.GitHubToken,
)
```

`githubAPIBaseURL` is the package constant `"https://api.github.com"` (main.go ~47). `libhttp "github.com/bborbe/http"` is already imported at main.go:20 and `net/http` at :9, so no new import is needed for the alias.

**Not GitHub — leave unwrapped:** `pkg/vaultapi/client.go:268` (`httpClient: &http.Client{Timeout: requestTimeout}`) talks to the vault API, not to `api.github.com`. Say so in the completion report so the every-site check is satisfied by justification rather than omission.

`github.com/bborbe/http` is a **direct** dependency at v1.26.32. Its `NewRoundTripperRetryWithBackoff(roundTripper, RetryBackoffOptions)` retries a 403/429 from the hosts in `RetryHosts`, sleeping the `Retry-After` duration (and the `X-RateLimit-Reset` delta for primary exhaustion), up to `MaxAttempts` (default 5), emitting `retry attempt=<n> status=<status> class=<class> wait=<duration>` per attempt.

⚠️ **`MaxWait` bounds one wait, not the call.** `MaxAttempts` multiplies it, so `MaxWait: 5s` would mean 25 seconds of sleeping inside the 30-second client — tolerable here but needlessly long, and it is the shape that broke other repos at a 15-second timeout. Use `MaxWait: 1 * time.Second`: 5 × 1s = 5s, comfortably inside 30s.

⚠️ **This row's client only posts a review comment.** `pkg/prcomment/pr_commenter.go` returns an error on any non-2xx. The task exempts row 17 from the observed-log-pair criterion because no `GITHUB_TOKEN` is set in either stage, so this change is evidenced by code only — do not attempt to run it against GitHub.
</context>

<requirements>
1. In `main.go`, add one unexported helper that takes the retry hosts, so a test can point it at a stub server:

   ```go
   // wrapRetryTransport returns client with its transport wrapped in the shared
   // rate-limit retry round tripper. A nil transport becomes http.DefaultTransport
   // first, so the wrap cannot panic on the first request. MaxWait bounds one
   // wait, not the call: MaxAttempts (default 5) multiplies it, and one second
   // keeps the worst case short.
   func wrapRetryTransport(client *http.Client, hosts []string) *http.Client {
       if client == nil {
           client = &http.Client{}
       }
       base := client.Transport
       if base == nil {
           base = http.DefaultTransport
       }
       client.Transport = libhttp.NewRoundTripperRetryWithBackoff(
           base,
           libhttp.RetryBackoffOptions{
               RetryHosts: hosts,
               MaxWait:    1 * time.Second,
           },
       )
       return client
   }
   ```

   If a file already declares a `wrapRetryTransport` (check `git grep -n wrapRetryTransport` first), extend that one instead of declaring a second.

2. In `main.go`, change the `prcomment.NewPRCommenter` call so its first argument is `wrapRetryTransport(&http.Client{Timeout: 30 * time.Second}, []string{"api.github.com"})`. Keep the 30-second `Timeout` and the other two arguments unchanged.

3. Do **not** wire `pkg/vaultapi/client.go` — it is not a GitHub client. State that explicitly in your completion report.

4. Do not change `pkg/prcomment`'s error wording, its request building, `githubAPIBaseURL`, or any exported signature.

5. Raise the dependency to the released tag: `go get github.com/bborbe/http@v1.28.1` then `go mod tidy`. **v1.28.1 is required** — v1.28.0 mislabels a 429 carrying positive `X-RateLimit-Remaining` with no `Retry-After` as `unclassified`, and that is the label the retry line carries. It is already a direct requirement, so confirm `go.mod` shows `v1.28.1` in the direct `require` block.

6. Add a test for `wrapRetryTransport` in a new `main_test.go` (or the existing main test file if one exists), in package `main`, using the same Ginkgo v2 / Gomega style as the repo. Pass `[]string{"127.0.0.1"}` as the hosts so the stub server is actually retried:
   a. **Retry fires.** Stub `httptest.Server` returns `429` with `Retry-After: 1` on the first request and `200` on the second; wrap a client with it; issue one GET; assert **exactly two requests** reached the server and no error.
   b. **Nil transport is safe.** Wrap `&http.Client{}` and assert the result's `Transport` is non-nil and is not `http.DefaultTransport`.
   c. **Total budget holds.** Stub returns `429` with `Retry-After: 4` every time; assert the response status is `429` (the transport returns the response rather than an error), **exactly one** request reached the server, and elapsed time is under five seconds.

7. Update `CHANGELOG.md` with one `## Unreleased` bullet describing the retry wiring. If no `## Unreleased` section exists, create one directly above the newest released `## vX.Y.Z` heading.

8. Before finishing, re-run `<verification>` and confirm it passes; then walk each numbered requirement against the change and report any that is unmet, including which `http.Client{` sites you left unwrapped and why.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git
- Existing tests must pass unchanged
- Only `main.go`, its test file, `go.mod`, `go.sum` and `CHANGELOG.md` change
- Do not change `pkg/vaultapi` or `pkg/prcomment`
- Do not add a dependency beyond the `bborbe/http` bump
</constraints>

<verification>
Run `ROOTDIR=/workspace make precommit` -- must pass.
</verification>
