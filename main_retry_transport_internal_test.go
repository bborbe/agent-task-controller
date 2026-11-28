// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("wrapRetryTransport", func() {
	It("retries a rate-limited response from a retry host", func() {
		var requests atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if requests.Add(1) == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		client := wrapRetryTransport(&http.Client{Timeout: 30 * time.Second}, []string{"127.0.0.1"})
		resp, err := client.Get(server.URL)
		Expect(err).To(BeNil())
		defer resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusOK))
		Expect(requests.Load()).To(Equal(int64(2)))
	})

	It("defaults a nil transport instead of panicking", func() {
		client := wrapRetryTransport(&http.Client{}, []string{"api.github.com"})
		Expect(client.Transport).NotTo(BeNil())
		Expect(client.Transport).NotTo(BeIdenticalTo(http.DefaultTransport))
	})

	It("defers a wait longer than MaxWait instead of blocking", func() {
		var requests atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.Header().Set("Retry-After", "4")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()

		client := wrapRetryTransport(&http.Client{Timeout: 30 * time.Second}, []string{"127.0.0.1"})
		start := time.Now()
		resp, err := client.Get(server.URL)
		elapsed := time.Since(start)
		Expect(err).To(BeNil())
		defer resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusTooManyRequests))
		Expect(requests.Load()).To(Equal(int64(1)))
		Expect(elapsed).To(BeNumerically("<", 5*time.Second))
	})
})
