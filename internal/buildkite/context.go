// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Class is the priority of a request in the rate budget.
type Class int

const (
	// ClassDrift is a periodic check. It has the lowest priority and a limited share, and it is the
	// class of a request that names none.
	ClassDrift Class = iota
	// ClassChange is a change of a user, or a deletion.
	ClassChange
	// ClassRecovery is the search for the result of an interrupted create.
	ClassRecovery

	classes = int(ClassRecovery) + 1
)

// String returns the name of the class in the telemetry.
func (c Class) String() string {
	switch c {
	case ClassRecovery:
		return "recovery"
	case ClassChange:
		return "change"
	default:
		return "drift"
	}
}

type (
	classKey     struct{}
	pointsKey    struct{}
	secretsKey   struct{}
	dateKey      struct{}
	operationKey struct{}
)

// operation describes a GraphQL request to the transport.
type operation struct {
	name  string
	query bool
}

// WithClass sets the priority of the requests of a context.
func WithClass(ctx context.Context, class Class) context.Context {
	return context.WithValue(ctx, classKey{}, min(max(class, ClassDrift), ClassRecovery))
}

func classOf(ctx context.Context) Class {
	class, _ := ctx.Value(classKey{}).(Class)

	return class
}

// WithPoints sets the expected cost of the GraphQL queries of a context. Without it, the budget uses
// the cost of the last query with the same name, or one point for the first. A batched query needs
// it, so that its first run stays within the share of the drift checks.
func WithPoints(ctx context.Context, points int) context.Context {
	return context.WithValue(ctx, pointsKey{}, points)
}

// WithSecrets names values that the requests of a context send. The client removes them from its
// errors, because Buildkite can repeat a refused value.
func WithSecrets(ctx context.Context, values ...string) context.Context {
	known, _ := ctx.Value(secretsKey{}).([]string)

	return context.WithValue(ctx, secretsKey{}, append(slices.Clone(known), values...))
}

func redact(ctx context.Context, text string) string {
	secrets, _ := ctx.Value(secretsKey{}).([]string)
	// The longest value goes first, because a value can be a part of another one.
	secrets = slices.SortedFunc(slices.Values(secrets), func(a, b string) int { return len(b) - len(a) })

	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}

	return text
}

func redactAll(ctx context.Context, texts []string) []string {
	for i, text := range texts {
		texts[i] = redact(ctx, text)
	}

	return texts
}

// CaptureDate returns a context, and a function that gives the time at Buildkite of the last response
// to a request of that context. The time is zero before the first response.
func CaptureDate(ctx context.Context) (context.Context, func() time.Time) {
	captured := &date{}

	return context.WithValue(ctx, dateKey{}, captured), captured.get
}

type date struct {
	mutex sync.Mutex
	value time.Time
}

func (d *date) get() time.Time {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	return d.value
}

func recordDate(ctx context.Context, header http.Header) {
	captured, ok := ctx.Value(dateKey{}).(*date)
	if !ok {
		return
	}

	value, err := http.ParseTime(header.Get("Date"))
	if err != nil {
		return
	}

	captured.mutex.Lock()
	defer captured.mutex.Unlock()

	captured.value = value
}
