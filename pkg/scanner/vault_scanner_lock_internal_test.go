// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner

import (
	"context"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("writeCounterReset Lock fields", func() {
	It("keeps the five Lock fields unchanged after the scanner counter reset", func() {
		ctx := context.Background()
		tmpDir, err := os.MkdirTemp("", "scanner-lock-*")
		Expect(err).NotTo(HaveOccurred())
		defer func() { Expect(os.RemoveAll(tmpDir)).To(Succeed()) }()

		const taskID = "33333333-3333-4333-8333-333333333333"
		path := filepath.Join(tmpDir, "lock-task.md")
		Expect(os.WriteFile(
			path,
			[]byte(
				"---\n"+
					"task_identifier: "+taskID+"\n"+
					"status: in_progress\n"+
					"trigger_count: 3\n"+
					"lock_cluster: six\n"+
					"lock_job: job-current\n"+
					"lock_id: lock-current\n"+
					"lock_valid_until: 2026-12-24T12:00:00Z\n"+
					"lock_keys:\n"+
					"  - lock_cluster\n"+
					"  - lock_id\n"+
					"---\n"+
					"body\n",
			),
			0600,
		)).To(Succeed())

		v := &vaultScanner{client: fileVault{dir: tmpDir}}
		written, writeErr := v.writeCounterReset(ctx, "lock-task.md", taskID)
		Expect(writeErr).To(BeFalse())
		Expect(written).To(Equal("lock-task.md"))

		raw, readErr := os.ReadFile(path)
		Expect(readErr).NotTo(HaveOccurred())
		fields, _, splitErr := splitRendered(ctx, raw)
		Expect(splitErr).NotTo(HaveOccurred())

		Expect(fields["trigger_count"]).To(BeNumerically("==", 0))
		Expect(fields["lock_cluster"]).To(Equal("six"))
		Expect(fields["lock_job"]).To(Equal("job-current"))
		Expect(fields["lock_id"]).To(Equal("lock-current"))
		Expect(fields["lock_valid_until"]).To(
			Equal(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
		)
		Expect(fields["lock_keys"]).To(ConsistOf("lock_cluster", "lock_id"))
	})
})
