#!/usr/bin/env bash
# DoD2 controller harness: the real planning-retry escalation gate with
# LOCK_ENABLED=true against the released vault-api v0.97.2 and git-rest v0.51.0
# on a throwaway bare remote. Meant for a Linux CI runner; never run on the Mac.
set -euo pipefail

GIT_REST_REF="${GIT_REST_REF:-v0.51.0}"
VAULT_API_REF="${VAULT_API_REF:-v0.97.2}"
WORKDIR="${WORKDIR:-$(mktemp -d)}"
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$WORKDIR"
PIDS=()

log() { echo "== $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }

trap 'kill "${PIDS[@]}" 2>/dev/null || true' EXIT

log "build git-rest @ $GIT_REST_REF"
git clone -q https://github.com/bborbe/git-rest "$WORKDIR/git-rest-src"
git -C "$WORKDIR/git-rest-src" checkout -q "$GIT_REST_REF"
(cd "$WORKDIR/git-rest-src" && go build -o "$WORKDIR/git-rest" .)
log "build vault-api @ $VAULT_API_REF"
git clone -q https://github.com/bborbe/vault-api "$WORKDIR/vault-api-src"
git -C "$WORKDIR/vault-api-src" checkout -q "$VAULT_API_REF"
(cd "$WORKDIR/vault-api-src" && go build -o "$WORKDIR/vault-api" .)

# throwaway bare remote with one planning-retry task
REPO="$WORKDIR/repo"
mkdir -p "$REPO"
git init -q --bare "$REPO/origin.git"
git init -q "$REPO/seed"
git -C "$REPO/seed" config user.email probe@example.com
git -C "$REPO/seed" config user.name probe
git -C "$REPO/seed" checkout -q -b main
mkdir -p "$REPO/seed/tasks" "$REPO/seed/Goals"
cat > "$REPO/seed/tasks/lock-retry-01.md" <<'EOF'
---
task_identifier: lock-retry-01
task_type: pr-review
status: in_progress
phase: planning
assignee: pr-reviewer-agent
planning_retry_count: 3
current_job: job-own
repository: bborbe/maintainer
pull_request_number: 62
---
## Objective

review the pull request
EOF
git -C "$REPO/seed" add -A
git -C "$REPO/seed" commit -q -m seed
git -C "$REPO/seed" remote add origin "$REPO/origin.git"
git -C "$REPO/seed" push -q origin main
git -C "$REPO/origin.git" symbolic-ref HEAD refs/heads/main
git clone -q "$REPO/origin.git" "$REPO/clone"
git -C "$REPO/clone" config user.email probe@example.com
git -C "$REPO/clone" config user.name probe

GR=19290
VA=19292
"$WORKDIR/git-rest" --listen "127.0.0.1:$GR" --repo "$REPO/clone" \
  --lock-enabled=true --cluster probe --pull-interval 2s \
  --git-user-name probe --git-user-email probe@example.com \
  > "$WORKDIR/git-rest.log" 2>&1 &
PIDS+=($!)
"$WORKDIR/vault-api" --listen "127.0.0.1:$VA" --vault-path "$REPO/clone" \
  --vault-name probe --tasks-dir tasks --goals-dir Goals \
  --git-rest-url "http://127.0.0.1:$GR" --lock-enabled=true \
  --refresh-interval 2s --changedset-min-interval 0s --stale-after 0 \
  > "$WORKDIR/vault-api.log" 2>&1 &
PIDS+=($!)

for _ in $(seq 1 120); do
  curl -sf "http://127.0.0.1:$VA/readiness" >/dev/null 2>&1 && break
  sleep 1
done
curl -sf "http://127.0.0.1:$VA/healthz" >/dev/null || fail "vault-api not healthy"
curl -sf "http://127.0.0.1:$GR/healthz" >/dev/null || fail "git-rest not healthy"
sleep 3

log "dev vault-api host: https://vault-api-openclaw.dev.nuke.benjamin-borbe.de (nuke dev deployed versions: vault-api v0.97.2, git-rest v0.51.0); harness local vault-api URL: http://127.0.0.1:$VA"
log "run TestLockDod2ControllerEscalation"
(cd "$REPO_ROOT" && \
  LOCK_DOD2_VAULT_URL="http://127.0.0.1:$VA" \
  LOCK_DOD2_TASK_ID="lock-retry-01" \
  go test -mod=mod -v -count=1 -timeout 10m ./pkg/command -run 'TestLockDod2ControllerEscalation$')

log "CONTROLLER LOCK DOD2 PROBE PASSED"
