// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ErrReadOnly is the refusal of a write by a read-only client.
var ErrReadOnly = errors.New("the client is read-only, so it sent no write")

// errNotSent marks a request that never left the operator.
var errNotSent = errors.New("the request was not sent")

// RateLimitedError says that the API allowance is used up.
type RateLimitedError struct {
	// RetryAfter is the time until the request can fit.
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("the Buildkite API allowance is used up for %s", e.RetryAfter.Round(time.Second))
}

// APIError is a response that is not a success, apart from a 429.
type APIError struct {
	// Status is the HTTP status.
	Status int
	// Message is the reason that Buildkite gave.
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Buildkite answered %d: %s", e.Status, e.Message)
}

// GraphQLError holds the errors of a GraphQL response with HTTP 200. The response can also hold data,
// so a caller of a mutation looks for the object before it reads this error.
type GraphQLError struct {
	Operation string
	Messages  []string
}

func (e *GraphQLError) Error() string {
	return fmt.Sprintf("Buildkite refused %s: %s", e.Operation, truncate(strings.Join(e.Messages, "; ")))
}

// IsNotFound reports a 404. Buildkite also answers 404 when the token has no access, so this is no
// proof that the object is gone.
func IsNotFound(err error) bool {
	var refusal *APIError

	return errors.As(err, &refusal) && refusal.Status == http.StatusNotFound
}

// Outcome says what a write did in Buildkite.
type Outcome int

const (
	// OutcomeUnknown means that the write can have taken effect.
	OutcomeUnknown Outcome = iota
	// OutcomeNothing means that the write changed nothing.
	OutcomeNothing
	// OutcomeDone means that Buildkite confirmed the write.
	OutcomeDone
)

// OutcomeOf reads the outcome of a write from its error. An error that it does not know is an unknown
// outcome, and so is each GraphQL error.
func OutcomeOf(err error) Outcome {
	if err == nil {
		return OutcomeDone
	}

	var limited *RateLimitedError
	if errors.Is(err, errNotSent) || errors.Is(err, ErrReadOnly) || errors.As(err, &limited) {
		return OutcomeNothing
	}

	var refusal *APIError
	if errors.As(err, &refusal) && refusal.Status >= 400 && refusal.Status < 500 &&
		refusal.Status != http.StatusRequestTimeout {
		return OutcomeNothing
	}

	return OutcomeUnknown
}

// maxMessage is the longest reason in an error, in bytes. The reason ends up in the status of a
// resource.
const maxMessage = 1024

// refusal is the body of an error response. REST uses message and errors, and GraphQL uses errors.
type refusal struct {
	Message string `json:"message"`
	Errors  []struct {
		Field   string `json:"field"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Reset float64 `json:"reset"`
}

// reason returns the text for a person. It never returns a body that is not in the expected form,
// such as the page of a proxy.
func (r refusal) reason(status int) string {
	parts := make([]string, 0, len(r.Errors)+1)
	if r.Message != "" {
		parts = append(parts, r.Message)
	}

	for _, one := range r.Errors {
		if text := strings.TrimSpace(strings.Join([]string{one.Field, one.Code, one.Message}, " ")); text != "" {
			parts = append(parts, text)
		}
	}

	if len(parts) == 0 {
		return http.StatusText(status)
	}

	return strings.Join(parts, "; ")
}

func parseRefusal(body []byte) refusal {
	var full refusal
	if json.Unmarshal(body, &full) == nil {
		return full
	}

	// The errors can have another form. The message alone is still useful.
	var short struct {
		Message string `json:"message"`
	}

	_ = json.Unmarshal(body, &short)

	return refusal{Message: short.Message}
}

func truncate(text string) string {
	if len(text) <= maxMessage {
		return text
	}

	return strings.ToValidUTF8(text[:maxMessage], "") + "…"
}
