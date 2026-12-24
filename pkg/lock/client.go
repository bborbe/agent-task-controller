// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lock

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bborbe/errors"
	"github.com/golang/glog"
)

//go:generate go run github.com/maxbrunsfeld/counterfeiter/v6@v6.12.2 -generate
//counterfeiter:generate -o ../../mocks/lock_client.go --fake-name FakeLockClient . Client

// ErrLockUnavailable is returned when the lock check could not produce an
// answer: a 503, a timeout, a transport failure, an unparseable body, or any
// status the contract does not define. It is never "free" or "taken".
var ErrLockUnavailable = stderrors.New("lock check unavailable")

// ErrLockNotFound is returned when the addressed task does not exist.
var ErrLockNotFound = stderrors.New("task not found")

// ErrLockBadRequest is returned when the task path is invalid.
var ErrLockBadRequest = stderrors.New("invalid task path")

// defaultRequestTimeout is the controller's check timeout. vault-api's own
// check timeout is 10 s, so the controller waits slightly longer.
const defaultRequestTimeout = 15 * time.Second

// maxResponseBodyBytes bounds how much of a check response we read before
// closing — defense in depth against a compromised or misconfigured upstream.
const maxResponseBodyBytes = 1 << 20 // 1 MiB

// Client is the vault-api lock check contract.
type Client interface {
	// Check reads the task's lock from the endpoint that really fetches the
	// served branch. A failed call is an error, never "free" or "taken".
	Check(ctx context.Context, taskID string) (*State, error)
}

// State is the task file's lock and task state as read from the remote head.
// The json tags match the check response's snake_case keys; decode the 200
// body directly into State.
type State struct {
	TaskID         string `json:"task_id"`
	Path           string `json:"path"`
	LockID         string `json:"lock_id"`
	LockValidUntil string `json:"lock_valid_until"` // raw RFC3339 as returned; empty when no lock
	LockJob        string `json:"lock_job"`
	Status         string `json:"status"`
	Phase          string `json:"phase"`
	HeadSHA        string `json:"head_sha"`
}

type client struct {
	baseURL          string
	gatewaySecret    string
	gatewayInitiator string
	httpClient       *http.Client
}

// NewClient builds a Client against baseURL with the default 15-second timeout.
// An empty gatewaySecret sends no auth headers, which is how a local vault-api
// is addressed.
func NewClient(baseURL, gatewaySecret, gatewayInitiator string) Client {
	return NewClientWithTimeout(baseURL, gatewaySecret, gatewayInitiator, defaultRequestTimeout)
}

// NewClientWithTimeout builds a Client against baseURL with an explicit request
// timeout.
func NewClientWithTimeout(
	baseURL, gatewaySecret, gatewayInitiator string,
	timeout time.Duration,
) Client {
	return &client{
		baseURL:          strings.TrimRight(baseURL, "/"),
		gatewaySecret:    gatewaySecret,
		gatewayInitiator: gatewayInitiator,
		httpClient: &http.Client{
			Timeout: timeout,
			// Refuse redirects so the gateway secret in X-Gateway-Secret is never
			// forwarded to a redirect target; a 3xx then falls through to the
			// unexpected-status mapping (ErrLockUnavailable).
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Check reads the task's lock from the remote head.
func (c *client) Check(ctx context.Context, taskID string) (*State, error) {
	target := c.baseURL + "/api/v1/tasks/" + url.PathEscape(taskID) + "/lock"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errors.Wrapf(ctx, ErrLockUnavailable, "build lock check %s: %v", taskID, err)
	}
	if c.gatewaySecret != "" {
		req.Header.Set("X-Gateway-Secret", c.gatewaySecret)
		req.Header.Set("X-Gateway-Initator", c.gatewayInitiator)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errors.Wrapf(ctx, ErrLockUnavailable, "check lock %s: %v", taskID, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBodyBytes))
		_ = resp.Body.Close()
	}()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if readErr != nil {
		return nil, errors.Wrapf(ctx, ErrLockUnavailable, "read lock check %s: %v", taskID, readErr)
	}
	glog.V(2).Infof(
		"event=lock_check task_id=%s status=%d bytes=%d",
		taskID,
		resp.StatusCode,
		len(raw),
	)
	if len(raw) > maxResponseBodyBytes {
		return nil, errors.Wrapf(
			ctx,
			ErrLockUnavailable,
			"lock check %s: response exceeds %d bytes",
			taskID,
			maxResponseBodyBytes,
		)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		return nil, errors.Wrapf(ctx, ErrLockBadRequest, "lock check %s", taskID)
	case http.StatusNotFound:
		return nil, errors.Wrapf(ctx, ErrLockNotFound, "lock check %s", taskID)
	default:
		return nil, errors.Wrapf(
			ctx,
			ErrLockUnavailable,
			"lock check %s: unexpected status %d",
			taskID,
			resp.StatusCode,
		)
	}

	var state State
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, errors.Wrapf(ctx, ErrLockUnavailable, "decode lock check %s: %v", taskID, err)
	}
	return &state, nil
}
