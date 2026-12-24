// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package command_test

import (
	"flag"
	"io"
	"os"

	"github.com/golang/glog"
	. "github.com/onsi/gomega"
)

// captureGlogInfo runs fn with glog INFO output captured and returns the captured
// bytes. glog's -logtostderr defaults to false, so info lines otherwise go to
// files; setting the flag routes them to stderr, which we redirect to a pipe. The
// previous flag value is restored alongside os.Stderr so later specs do not inherit
// glog-on-stderr. A drain goroutine reads the pipe concurrently, so fn can never
// block on a full 64 KB kernel pipe buffer. Ginkgo runs specs serially, so the
// global os.Stderr redirect is safe.
func captureGlogInfo(fn func()) string {
	return captureGlogOutput(fn)
}

// captureGlogWarnings mirrors the scanner's helper: it captures glog WARNING (and
// INFO) output written to stderr while fn runs, for event assertions.
func captureGlogWarnings(fn func()) string {
	return captureGlogOutput(fn)
}

func captureGlogOutput(fn func()) (out string) {
	oldLogToStderr := flag.Lookup("logtostderr").Value.String()
	Expect(flag.Set("logtostderr", "true")).To(Succeed())
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	Expect(err).NotTo(HaveOccurred())
	os.Stderr = w

	type drainResult struct {
		out []byte
		err error
	}
	done := make(chan drainResult, 1)
	go func() {
		b, rerr := io.ReadAll(r)
		done <- drainResult{out: b, err: rerr}
	}()

	// The cleanup is deferred so a panic inside fn (e.g. a failed Gomega
	// assertion placed inside the closure) still restores os.Stderr and the
	// logtostderr flag and closes the pipe before the panic continues.
	defer func() {
		// Flush glog's buffers into the pipe FIRST, then restore os.Stderr before
		// closing the writer so glog's flushDaemon goroutine can never write into a
		// closed pipe mid-read, then close the writer so the drain goroutine sees EOF.
		glog.Flush()
		os.Stderr = oldStderr
		_ = flag.Set("logtostderr", oldLogToStderr)
		_ = w.Close()

		res := <-done
		_ = r.Close()
		if recovered := recover(); recovered != nil {
			panic(recovered)
		}
		Expect(res.err).NotTo(HaveOccurred())
		out = string(res.out)
	}()

	fn()
	return ""
}
