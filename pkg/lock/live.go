// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lock

import "time"

// SkewMargin is the 2-minute clock margin S from the design.
const SkewMargin = 120 * time.Second

// validUntil parses State.LockValidUntil as RFC3339 UTC. An empty or
// unparseable value reports false.
func (s *State) validUntil() (time.Time, bool) {
	if s.LockValidUntil == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, s.LockValidUntil)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

// Live reports whether the state carries a live lock: lock_id non-empty and
// (lock_valid_until unparseable or lock_valid_until + S >= now). An unparseable
// end time with a lock id counts as live so the caller fails closed.
func Live(state *State, now time.Time) bool {
	if state.LockID == "" {
		return false
	}
	until, ok := state.validUntil()
	if !ok {
		return true
	}
	return !until.Add(SkewMargin).Before(now)
}

// Expired reports a lock whose lock_id is non-empty and whose
// lock_valid_until + S < now.
func Expired(state *State, now time.Time) bool {
	if state.LockID == "" {
		return false
	}
	until, ok := state.validUntil()
	if !ok {
		return false
	}
	return until.Add(SkewMargin).Before(now)
}

// Free reports a state with no lock (empty lock_id).
func Free(state *State) bool {
	return state.LockID == ""
}
