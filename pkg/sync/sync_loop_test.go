// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package sync_test

import (
	"context"
	"errors"
	"time"

	lib "github.com/bborbe/agent"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/agent-task-controller/mocks"
	"github.com/bborbe/agent-task-controller/pkg/metrics"
	"github.com/bborbe/agent-task-controller/pkg/scanner"
	pkgsync "github.com/bborbe/agent-task-controller/pkg/sync"
)

var _ = Describe("SyncLoop", func() {
	var (
		ctx           context.Context
		cancel        context.CancelFunc
		fakeScanner   *mocks.VaultScanner
		fakePublisher *mocks.TaskPublisher
		resultsCh     chan scanner.ScanResult
		syncLoop      pkgsync.SyncLoop
		runErr        chan error
	)

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background())
		fakeScanner = &mocks.VaultScanner{}
		fakePublisher = &mocks.TaskPublisher{}
		resultsCh = make(chan scanner.ScanResult, 10)
		ch := resultsCh // capture by value to avoid race with next BeforeEach

		fakeScanner.RunStub = func(ctx context.Context, results chan<- scanner.ScanResult) error {
			for {
				select {
				case <-ctx.Done():
					return nil
				case r := <-ch:
					results <- r
				}
			}
		}

		syncLoop = pkgsync.NewSyncLoop(
			fakeScanner,
			fakePublisher,
			make(chan struct{}, 1),
			metrics.New(),
		)
		runErr = make(chan error, 1)
		sl := syncLoop
		errCh := runErr
		go func() {
			errCh <- sl.Run(ctx)
		}()
	})

	AfterEach(func() {
		cancel()
	})

	It("calls PublishChanged for a changed task in scan result", func() {
		task := lib.Task{
			TaskIdentifier: lib.TaskIdentifier("test-uuid"),
			Frontmatter:    lib.TaskFrontmatter{"status": "next"},
			Content:        lib.TaskContent("# Test"),
		}
		fakePublisher.PublishChangedReturns(nil)
		resultsCh <- scanner.ScanResult{Changed: []lib.Task{task}}

		Eventually(fakePublisher.PublishChangedCallCount, time.Second).Should(Equal(1))
		_, publishedTask := fakePublisher.PublishChangedArgsForCall(0)
		Expect(publishedTask.TaskIdentifier).To(Equal(task.TaskIdentifier))
	})

	It("publishes a task pinned to another cluster with its pin intact", func() {
		task := lib.Task{
			TaskIdentifier: lib.TaskIdentifier("test-uuid"),
			Frontmatter:    lib.TaskFrontmatter{"status": "in_progress", "cluster": "sun"},
			Content:        lib.TaskContent("# Test"),
		}
		fakePublisher.PublishChangedReturns(nil)
		resultsCh <- scanner.ScanResult{Changed: []lib.Task{task}}

		Eventually(fakePublisher.PublishChangedCallCount, time.Second).Should(Equal(1))
		Consistently(fakePublisher.PublishChangedCallCount, 100*time.Millisecond).Should(Equal(1))
		_, publishedTask := fakePublisher.PublishChangedArgsForCall(0)
		Expect(publishedTask.Frontmatter["cluster"]).To(Equal("sun"))
	})

	It("calls PublishDeleted for a deleted identifier in scan result", func() {
		id := lib.TaskIdentifier("24 Tasks/deleted.md")
		fakePublisher.PublishDeletedReturns(nil)
		resultsCh <- scanner.ScanResult{Deleted: []lib.TaskIdentifier{id}}

		Eventually(fakePublisher.PublishDeletedCallCount, time.Second).Should(Equal(1))
		_, publishedID := fakePublisher.PublishDeletedArgsForCall(0)
		Expect(publishedID).To(Equal(id))
	})

	It("returns error when PublishChanged fails", func() {
		task := lib.Task{
			TaskIdentifier: lib.TaskIdentifier("test-uuid"),
		}
		fakePublisher.PublishChangedReturns(errors.New("publish failed"))
		resultsCh <- scanner.ScanResult{Changed: []lib.Task{task}}

		Eventually(
			runErr,
			time.Second,
		).Should(Receive(MatchError(ContainSubstring("publish failed"))))
	})

	It("returns error when PublishDeleted fails", func() {
		id := lib.TaskIdentifier("24 Tasks/deleted.md")
		fakePublisher.PublishDeletedReturns(errors.New("publish failed"))
		resultsCh <- scanner.ScanResult{Deleted: []lib.TaskIdentifier{id}}

		Eventually(
			runErr,
			time.Second,
		).Should(Receive(MatchError(ContainSubstring("publish failed"))))
	})

	It("commits the cycle only after every event was published", func() {
		task := lib.Task{
			TaskIdentifier: lib.TaskIdentifier("test-uuid"),
			Frontmatter:    lib.TaskFrontmatter{"status": "next"},
			Content:        lib.TaskContent("# Test"),
		}
		order := make([]string, 0, 2)
		fakePublisher.PublishChangedCalls(func(
			_ context.Context, _ lib.Task,
		) error {
			order = append(order, "publish")
			return nil
		})
		committed := make(chan struct{})
		resultsCh <- scanner.ScanResult{
			Changed: []lib.Task{task},
			Commit: func(context.Context) {
				order = append(order, "commit")
				close(committed)
			},
		}
		Eventually(committed, time.Second).Should(BeClosed())
		Expect(order).To(Equal([]string{"publish", "commit"}))
	})

	It("aborts the cycle and does not commit when a publish fails", func() {
		task := lib.Task{
			TaskIdentifier: lib.TaskIdentifier("test-uuid"),
			Frontmatter:    lib.TaskFrontmatter{"status": "next"},
			Content:        lib.TaskContent("# Test"),
		}
		fakePublisher.PublishChangedReturns(errors.New("publish failed"))
		aborted := make(chan struct{})
		commitCalled := make(chan struct{})
		resultsCh <- scanner.ScanResult{
			Changed: []lib.Task{task},
			Commit: func(context.Context) {
				close(commitCalled)
			},
			Abort: func() {
				close(aborted)
			},
		}
		Eventually(aborted, time.Second).Should(BeClosed())
		Consistently(commitCalled, 100*time.Millisecond).ShouldNot(BeClosed())
		Eventually(
			runErr,
			time.Second,
		).Should(Receive(MatchError(ContainSubstring("publish failed"))))
	})

	It("returns nil when context is cancelled", func() {
		cancel()
		Eventually(runErr, time.Second).Should(Receive(BeNil()))
	})

	Describe("Trigger", func() {
		It("does not block when called", func() {
			syncLoop.Trigger()
			syncLoop.Trigger() // second call should also not block (buffered channel, non-blocking send)
		})
	})
})
