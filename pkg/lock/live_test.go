// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lock_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/agent-task-controller/pkg/lock"
)

var _ = Describe("Live predicate", func() {
	var now time.Time

	BeforeEach(func() {
		now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	})

	It("reports a future valid-until as live", func() {
		state := &lock.State{
			LockID:         "lock-abc",
			LockValidUntil: "2026-12-24T12:05:00Z",
		}

		Expect(lock.Live(state, now)).To(BeTrue())
		Expect(lock.Expired(state, now)).To(BeFalse())
		Expect(lock.Free(state)).To(BeFalse())
	})

	It("treats an unparseable valid-until with a lock id as live (fail closed)", func() {
		state := &lock.State{
			LockID:         "lock-abc",
			LockValidUntil: "not-a-timestamp",
		}

		Expect(lock.Live(state, now)).To(BeTrue())
		Expect(lock.Expired(state, now)).To(BeFalse())
		Expect(lock.Free(state)).To(BeFalse())
	})

	It("treats an empty valid-until with a lock id as live (fail closed)", func() {
		state := &lock.State{
			LockID:         "lock-abc",
			LockValidUntil: "",
		}

		Expect(lock.Live(state, now)).To(BeTrue())
		Expect(lock.Expired(state, now)).To(BeFalse())
	})

	It("reports an expired lock when valid-until plus S is before now", func() {
		state := &lock.State{
			LockID:         "lock-abc",
			LockValidUntil: "2026-12-24T11:57:59Z",
		}

		Expect(lock.Expired(state, now)).To(BeTrue())
		Expect(lock.Live(state, now)).To(BeFalse())
		Expect(lock.Free(state)).To(BeFalse())
	})

	It("treats valid-until plus S equal to now as live (boundary)", func() {
		state := &lock.State{
			LockID:         "lock-abc",
			LockValidUntil: "2026-12-24T11:58:00Z",
		}

		Expect(lock.Live(state, now)).To(BeTrue())
		Expect(lock.Expired(state, now)).To(BeFalse())
	})

	It("reports a free state when lock_id is empty", func() {
		state := &lock.State{
			LockID:         "",
			LockValidUntil: "2026-12-24T11:00:00Z",
		}

		Expect(lock.Free(state)).To(BeTrue())
		Expect(lock.Live(state, now)).To(BeFalse())
		Expect(lock.Expired(state, now)).To(BeFalse())
	})

	It("exposes the 2-minute skew margin", func() {
		Expect(lock.SkewMargin).To(Equal(120 * time.Second))
	})
})
