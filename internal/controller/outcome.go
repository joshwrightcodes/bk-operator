// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"errors"
	"fmt"
	"time"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
)

const (
	// localRetry is the wait before a check that sends nothing to Buildkite.
	localRetry = time.Minute
	// refusedRetry is the wait after a refusal. A person may have to act in Buildkite, and nothing
	// tells the operator when that happens.
	refusedRetry = 10 * time.Minute
	// recoveryRetry is the wait between two searches for an object whose create has no known result.
	recoveryRetry = 30 * time.Second
	// recoveryDelay is how long after a create a search can still miss the new object.
	recoveryDelay = 2 * time.Minute
)

// stopped is the error of a pass that ends in a state which the resource reports with a reason.
type stopped struct {
	reason  string
	message string
	// retry is the wait before the next pass. Zero means the interval of the drift checks.
	retry time.Duration
}

func (s *stopped) Error() string { return s.reason + ": " + s.message }

func stop(retry time.Duration, reason, format string, args ...any) error {
	return &stopped{reason: reason, message: fmt.Sprintf(format, args...), retry: retry}
}

// remoteError marks an error of a call to Buildkite, so that the status reports it. An error of the
// Kubernetes API has no place there.
type remoteError struct{ err error }

func (e *remoteError) Error() string { return e.err.Error() }

func (e *remoteError) Unwrap() error { return e.err }

func remote(err error) error {
	if err == nil {
		return nil
	}

	return &remoteError{err: err}
}

// explain turns an error of Buildkite into the reason that the resource reports. The second result says
// that the queue should retry with its own back-off, because the failure is temporary.
func explain(err error) (*stopped, bool) {
	if known, ok := errors.AsType[*stopped](err); ok {
		return known, false
	}

	failure, ok := errors.AsType[*remoteError](err)
	if !ok {
		return nil, true
	}

	if limited, ok := errors.AsType[*buildkite.RateLimitedError](failure); ok {
		return &stopped{
			reason:  v1alpha1.ReasonRateLimited,
			message: "The allowance of the Buildkite API is used up. The operator tries again.",
			retry:   max(limited.RetryAfter, time.Second),
		}, false
	}

	if buildkite.OutcomeOf(failure) == buildkite.OutcomeNothing {
		return &stopped{
			reason:  v1alpha1.ReasonRequestRefused,
			message: "Buildkite refused the request: " + failure.Error(),
			retry:   refusedRetry,
		}, false
	}

	return &stopped{
		reason:  v1alpha1.ReasonRequestFailed,
		message: "The request to Buildkite failed, and the operator tries again: " + failure.Error(),
	}, true
}
