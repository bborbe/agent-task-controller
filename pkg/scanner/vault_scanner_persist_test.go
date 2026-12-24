// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package scanner_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	lib "github.com/bborbe/agent"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/scanner"
)

// recordingHashStore is an in-memory scanner.HashStore that records every Save
// and Reset, so a test can assert the commit ordering and batching.
type recordingHashStore struct {
	entries      map[string]scanner.HashEntry
	saves        int
	savedChanged []int
	savedDeleted []int
	resets       int
	loadErr      error
}

func (s *recordingHashStore) Load(
	_ context.Context,
) (map[string]scanner.HashEntry, error) {
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	out := make(map[string]scanner.HashEntry, len(s.entries))
	for path, entry := range s.entries {
		out[path] = entry
	}
	return out, nil
}

func (s *recordingHashStore) Save(
	_ context.Context,
	changed map[string]scanner.HashEntry,
	deleted []string,
) error {
	s.saves++
	s.savedChanged = append(s.savedChanged, len(changed))
	s.savedDeleted = append(s.savedDeleted, len(deleted))
	if s.entries == nil {
		s.entries = make(map[string]scanner.HashEntry)
	}
	for path, entry := range changed {
		s.entries[path] = entry
	}
	for _, path := range deleted {
		delete(s.entries, path)
	}
	return nil
}

func (s *recordingHashStore) Reset(_ context.Context) error {
	s.resets++
	s.entries = make(map[string]scanner.HashEntry)
	return nil
}

var _ = Describe("VaultScanner persisted hashes", func() {
	var (
		ctx     context.Context
		tmpDir  string
		taskDir string
		results chan scanner.ScanResult
		store   *recordingHashStore
	)

	writeTask := func(name, id, status, assignee, body string) string {
		content := "---\ntask_identifier: " + id +
			"\nstatus: " + status +
			"\nphase: execution" +
			"\nassignee: " + assignee +
			"\n---\n# body\n" + body + "\n"
		path := filepath.Join(tmpDir, taskDir, name+".md")
		Expect(os.WriteFile(path, []byte(content), 0600)).To(Succeed())
		return path
	}

	newScanner := func() scanner.VaultScanner {
		return scanner.NewVaultScanner(
			&testGitClient{path: tmpDir},
			taskDir,
			time.Second,
			make(chan struct{}),
			metrics.New(),
			true,
			"test-vault",
			0,
			scanner.WithHashStore(store),
		)
	}

	cycle := func(s scanner.VaultScanner) scanner.ScanResult {
		s.RunCycle(ctx, results)
		var result scanner.ScanResult
		Expect(results).To(Receive(&result))
		return result
	}

	BeforeEach(func() {
		ctx = context.Background()
		var err error
		tmpDir, err = os.MkdirTemp("", "scanner-persist-test-*")
		Expect(err).To(BeNil())
		taskDir = "24 Tasks"
		Expect(os.MkdirAll(filepath.Join(tmpDir, taskDir), 0750)).To(Succeed())
		mustInitGitRepo(tmpDir)
		results = make(chan scanner.ScanResult, 1)
		store = &recordingHashStore{}
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	It("publishes nothing unchanged after a restart, and publishes what changed, vanished or appeared while down", func() {
		writeTask("keep", "11111111-1111-4111-8111-111111111111", "in_progress", "claude", "same")
		writeTask("changed", "22222222-2222-4222-8222-222222222222", "in_progress", "claude", "before")
		writeTask("deleted", "33333333-3333-4333-8333-333333333333", "in_progress", "claude", "gone")

		first := newScanner()
		r1 := cycle(first)
		Expect(r1.Changed).To(HaveLen(3))
		Expect(r1.Commit).ToNot(BeNil())
		r1.Commit(ctx)

		// While the controller is down: one task changes, one disappears, one is new.
		writeTask("changed", "22222222-2222-4222-8222-222222222222", "in_progress", "claude", "after")
		Expect(os.Remove(filepath.Join(tmpDir, taskDir, "deleted.md"))).To(Succeed())
		writeTask("new", "44444444-4444-4444-8444-444444444444", "in_progress", "claude", "new")

		restarted := newScanner()
		r2 := cycle(restarted)
		Expect(r2.Changed).To(HaveLen(2))
		Expect(r2.Changed[0].TaskIdentifier).To(Equal(lib.TaskIdentifier("22222222-2222-4222-8222-222222222222")))
		Expect(r2.Changed[1].TaskIdentifier).To(Equal(lib.TaskIdentifier("44444444-4444-4444-8444-444444444444")))
		Expect(r2.Deleted).To(ConsistOf(lib.TaskIdentifier("33333333-3333-4333-8333-333333333333")))
		r2.Commit(ctx)

		// A third restart publishes nothing: the store now matches the vault.
		third := newScanner()
		r3 := cycle(third)
		Expect(r3.Changed).To(BeEmpty())
		Expect(r3.Deleted).To(BeEmpty())
	})

	It("republishes once when the process dies after publishing before the store save", func() {
		writeTask("first", "11111111-1111-4111-8111-111111111111", "in_progress", "claude", "x")
		s1 := newScanner()
		r1 := cycle(s1)
		r1.Commit(ctx)

		writeTask("second", "22222222-2222-4222-8222-222222222222", "in_progress", "claude", "y")
		s2 := newScanner()
		r2 := cycle(s2)
		Expect(r2.Changed).To(HaveLen(1))
		// The process dies here: published, Commit never called.
		Expect(store.saves).To(Equal(1))

		s3 := newScanner()
		r3 := cycle(s3)
		Expect(r3.Changed).To(HaveLen(1))
		Expect(r3.Changed[0].TaskIdentifier).To(Equal(lib.TaskIdentifier("22222222-2222-4222-8222-222222222222")))
	})

	It("publishes again on the next cycle when the publish failed and Abort was called", func() {
		writeTask("task", "11111111-1111-4111-8111-111111111111", "in_progress", "claude", "x")
		s := newScanner()
		r1 := cycle(s)
		Expect(r1.Changed).To(HaveLen(1))
		r1.Abort()
		Expect(store.saves).To(Equal(0))

		r2 := cycle(s)
		Expect(r2.Changed).To(HaveLen(1))
		Expect(r2.Changed[0].TaskIdentifier).To(Equal(lib.TaskIdentifier("11111111-1111-4111-8111-111111111111")))
		r2.Commit(ctx)
		Expect(store.saves).To(Equal(1))
	})

	It("starts empty and publishes everything once when the store is corrupt", func() {
		writeTask("a", "11111111-1111-4111-8111-111111111111", "in_progress", "claude", "a")
		writeTask("b", "22222222-2222-4222-8222-222222222222", "in_progress", "claude", "b")
		store.loadErr = errors.New("corrupt store")

		s1 := newScanner()
		r1 := cycle(s1)
		Expect(r1.Changed).To(HaveLen(2))
		Expect(store.resets).To(Equal(1))
		r1.Commit(ctx)

		store.loadErr = nil
		s2 := newScanner()
		r2 := cycle(s2)
		Expect(r2.Changed).To(BeEmpty())
	})

	It("saves one batch per cycle, not one transaction per task", func() {
		writeTask("a", "11111111-1111-4111-8111-111111111111", "in_progress", "claude", "a")
		writeTask("b", "22222222-2222-4222-8222-222222222222", "in_progress", "claude", "b")
		writeTask("c", "33333333-3333-4333-8333-333333333333", "in_progress", "claude", "c")
		s := newScanner()
		r := cycle(s)
		Expect(r.Changed).To(HaveLen(3))
		r.Commit(ctx)
		Expect(store.saves).To(Equal(1))
		Expect(store.savedChanged).To(Equal([]int{3}))
	})
})
