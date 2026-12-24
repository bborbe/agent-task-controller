// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lock_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/bborbe/agent-task-controller/pkg/lock"
)

type recordedRequest struct {
	method      string
	escapedPath string
	header      http.Header
}

type recordingServer struct {
	mu  sync.Mutex
	req recordedRequest
}

func (r *recordingServer) capture(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.req = recordedRequest{
		method:      req.Method,
		escapedPath: req.URL.EscapedPath(),
		header:      req.Header.Clone(),
	}
}

func (r *recordingServer) captured() recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.req
}

func respond(status int, body string, rec *recordingServer) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		rec.capture(req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

var _ = Describe("Client", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	Context("Check succeeds", func() {
		It("decodes every field of a locked task", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{
				"task_id": "task-123",
				"path": "tasks/task-123.md",
				"lock_id": "lock-abc",
				"lock_valid_until": "2026-12-24T12:05:00Z",
				"lock_job": "implement",
				"status": "in_progress",
				"phase": "implementing",
				"head_sha": "deadbeef"
			}`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "secret", "agent-task-controller")
			state, err := client.Check(ctx, "task-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(state).To(Equal(&lock.State{
				TaskID:         "task-123",
				Path:           "tasks/task-123.md",
				LockID:         "lock-abc",
				LockValidUntil: "2026-12-24T12:05:00Z",
				LockJob:        "implement",
				Status:         "in_progress",
				Phase:          "implementing",
				HeadSHA:        "deadbeef",
			}))
		})

		It("decodes a free task with empty lock fields", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{
				"task_id": "task-123",
				"path": "tasks/task-123.md",
				"lock_id": "",
				"lock_valid_until": "",
				"lock_job": "",
				"status": "open",
				"phase": "planning",
				"head_sha": "abc123"
			}`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "", "agent-task-controller")
			state, err := client.Check(ctx, "task-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(lock.Free(state)).To(BeTrue())
			Expect(state.LockID).To(BeEmpty())
			Expect(state.LockJob).To(BeEmpty())
			Expect(state.LockValidUntil).To(BeEmpty())
		})
	})

	Context("Check request shape", func() {
		It("issues a GET to /api/v1/tasks/<id>/lock with gateway headers", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{"task_id":"task-123"}`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL+"/", "secret-value", "agent-task-controller")
			_, err := client.Check(ctx, "task-123")

			Expect(err).NotTo(HaveOccurred())
			captured := rec.captured()
			Expect(captured.method).To(Equal(http.MethodGet))
			Expect(captured.escapedPath).To(Equal("/api/v1/tasks/task-123/lock"))
			Expect(captured.header.Get("X-Gateway-Secret")).To(Equal("secret-value"))
			Expect(captured.header.Get("X-Gateway-Initator")).To(Equal("agent-task-controller"))
		})

		It("escapes a task id containing a slash and a space", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{"task_id":"tasks/with space"}`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "secret-value", "agent-task-controller")
			_, err := client.Check(ctx, "tasks/with space")

			Expect(err).NotTo(HaveOccurred())
			Expect(rec.captured().escapedPath).To(Equal("/api/v1/tasks/tasks%2Fwith%20space/lock"))
		})

		It("sends neither gateway header when the secret is empty", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{"task_id":"task-123"}`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "", "agent-task-controller")
			_, err := client.Check(ctx, "task-123")

			Expect(err).NotTo(HaveOccurred())
			captured := rec.captured()
			_, hasSecret := captured.header["X-Gateway-Secret"]
			_, hasInitiator := captured.header["X-Gateway-Initator"]
			Expect(hasSecret).To(BeFalse())
			Expect(hasInitiator).To(BeFalse())
		})
	})

	Context("Check status mapping", func() {
		DescribeTable("maps non-200 statuses to sentinels",
			func(status int, expected error) {
				rec := &recordingServer{}
				server := respond(status, `{"error":"something"}`, rec)
				DeferCleanup(server.Close)

				client := lock.NewClient(server.URL, "secret-value", "agent-task-controller")
				state, err := client.Check(ctx, "task-123")

				Expect(state).To(BeNil())
				Expect(errors.Is(err, expected)).To(BeTrue(), "got error: %v", err)
			},
			Entry("503 is unavailable", http.StatusServiceUnavailable, lock.ErrLockUnavailable),
			Entry("404 is not found", http.StatusNotFound, lock.ErrLockNotFound),
			Entry("400 is bad request", http.StatusBadRequest, lock.ErrLockBadRequest),
			Entry("500 is unavailable", http.StatusInternalServerError, lock.ErrLockUnavailable),
			Entry("429 is unavailable", http.StatusTooManyRequests, lock.ErrLockUnavailable),
		)

		It("never includes the gateway secret in an error string", func() {
			rec := &recordingServer{}
			server := respond(http.StatusServiceUnavailable, `{"error":"upstream"}`, rec)
			DeferCleanup(server.Close)

			const secret = "super-secret-gateway-value"
			client := lock.NewClient(server.URL, secret, "agent-task-controller")
			_, err := client.Check(ctx, "task-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).NotTo(ContainSubstring(secret))
		})
	})

	Context("Check failures", func() {
		It("returns ErrLockUnavailable on a timeout", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					time.Sleep(200 * time.Millisecond)
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"task_id":"task-123"}`))
				}),
			)
			DeferCleanup(server.Close)

			client := lock.NewClientWithTimeout(
				server.URL,
				"secret-value",
				"agent-task-controller",
				30*time.Millisecond,
			)
			state, err := client.Check(ctx, "task-123")

			Expect(state).To(BeNil())
			Expect(errors.Is(err, lock.ErrLockUnavailable)).To(BeTrue(), "got error: %v", err)
		})

		It("returns ErrLockUnavailable on a transport error", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					w.WriteHeader(http.StatusOK)
				}),
			)
			baseURL := server.URL
			server.Close()

			client := lock.NewClient(baseURL, "secret-value", "agent-task-controller")
			state, err := client.Check(ctx, "task-123")

			Expect(state).To(BeNil())
			Expect(errors.Is(err, lock.ErrLockUnavailable)).To(BeTrue(), "got error: %v", err)
		})

		It("does not follow a redirect to another host", func() {
			target := &recordingServer{}
			targetServer := respond(http.StatusOK, `{"lock_id":"x"}`, target)
			defer targetServer.Close()
			redirector := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					http.Redirect(
						w,
						req,
						targetServer.URL+"/api/v1/tasks/task-123/lock",
						http.StatusFound,
					)
				}),
			)
			defer redirector.Close()

			client := lock.NewClient(redirector.URL, "secret", "agent-task-controller")
			_, err := client.Check(ctx, "task-123")
			Expect(errors.Is(err, lock.ErrLockUnavailable)).To(BeTrue())
			Expect(target.captured().method).To(Equal(""))
		})

		It("returns ErrLockUnavailable on a malformed 200 body", func() {
			rec := &recordingServer{}
			server := respond(http.StatusOK, `{"task_id":`, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "secret-value", "agent-task-controller")
			state, err := client.Check(ctx, "task-123")

			Expect(state).To(BeNil())
			Expect(errors.Is(err, lock.ErrLockUnavailable)).To(BeTrue(), "got error: %v", err)
		})

		It("returns ErrLockUnavailable on a 200 body exceeding 1 MiB", func() {
			oversized := `{"task_id":"` + strings.Repeat("a", 1<<20) + `"}`
			rec := &recordingServer{}
			server := respond(http.StatusOK, oversized, rec)
			DeferCleanup(server.Close)

			client := lock.NewClient(server.URL, "secret-value", "agent-task-controller")
			state, err := client.Check(ctx, "task-123")

			Expect(state).To(BeNil())
			Expect(errors.Is(err, lock.ErrLockUnavailable)).To(BeTrue(), "got error: %v", err)
		})
	})
})
