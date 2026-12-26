// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/buildkite/go-buildkite/v5"
	"github.com/go-logr/logr"
	"k8s.io/utils/clock"
)

const (
	// pageSize is the largest page of the REST API.
	pageSize = 100
	// firstRetry is the wait after a failed pass. It doubles with each failure, up to the interval.
	firstRetry = 30 * time.Second
)

// Page is a part of a batched read. An empty Next ends the read.
type Page[T any] struct {
	Objects []T
	Next    string
}

// PageFunc reads the page at a cursor. The cursor of the first page is empty.
type PageFunc[T any] func(ctx context.Context, cursor string) (Page[T], error)

// RESTPages makes a PageFunc from a list call of the REST client.
func RESTPages[T any](
	list func(ctx context.Context, options buildkite.ListOptions) ([]T, *buildkite.Response, error),
) PageFunc[T] {
	return func(ctx context.Context, cursor string) (Page[T], error) {
		options := buildkite.ListOptions{Page: 1, PerPage: pageSize}

		if cursor != "" {
			number, err := strconv.Atoi(cursor)
			if err != nil {
				return Page[T]{}, fmt.Errorf("read the page number: %w", err)
			}

			options.Page = number
		}

		objects, response, err := list(ctx, options)
		if err != nil {
			return Page[T]{}, err
		}

		page := Page[T]{Objects: objects}
		if response.NextPage != 0 {
			page.Next = strconv.Itoa(response.NextPage)
		}

		return page, nil
	}
}

// SnapshotOptions configures a Snapshot.
type SnapshotOptions struct {
	// Interval is the time between two reads of an object.
	Interval time.Duration
	// Clock is the time source. Nil means the clock of the machine.
	Clock clock.WithTicker
	// Logger receives the failed passes.
	Logger logr.Logger
}

// Snapshot holds the last batched read of the objects of one kind. It can be out of date, so a
// caller reads an object on its own before it acts on a difference or on a missing object.
type Snapshot[T any] struct {
	options SnapshotOptions
	key     func(T) string
	fetch   PageFunc[T]

	mutex   sync.RWMutex
	entries map[string]Reading[T]
	// complete is the start of the last pass that read every page.
	complete time.Time
	// pages is the number of pages of that pass.
	pages int
}

// Reading is what the snapshot knows of one object.
type Reading[T any] struct {
	// Object is shared with other callers, so a caller does not change it.
	Object T
	// Found is false if a complete pass did not have the object.
	Found bool
	// At is a time before the read, at which Buildkite had this state or an older one.
	At time.Time
}

// NewSnapshot returns an empty snapshot. The key of an object is its external ID, and Run fills the
// snapshot.
func NewSnapshot[T any](options SnapshotOptions, key func(T) string, fetch PageFunc[T]) (*Snapshot[T], error) {
	if options.Interval <= 0 {
		return nil, fmt.Errorf("the interval of the drift checks is %s, and it has to be above 0", options.Interval)
	}

	if options.Clock == nil {
		options.Clock = clock.RealClock{}
	}

	return &Snapshot[T]{options: options, key: key, fetch: fetch, entries: map[string]Reading[T]{}}, nil
}

// Lookup returns what the snapshot knows of an object, if it read this after a given time. That time
// is the end of the last write to the object, so an old snapshot never undoes a new change. Without
// such a reading, the second result is false.
func (s *Snapshot[T]) Lookup(id string, since time.Time) (Reading[T], bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	reading, found := s.entries[id]
	if !found {
		reading = Reading[T]{At: s.complete}
	}

	if !reading.At.After(since) {
		return Reading[T]{}, false
	}

	return reading, true
}

// Run reads all objects again and again, until the context ends. The first pass runs at once. The
// pages of each later pass spread over the interval.
func (s *Snapshot[T]) Run(ctx context.Context) error {
	ctx = WithClass(ctx, ClassDrift)
	retry := firstRetry

	for ctx.Err() == nil {
		wait := s.options.Interval

		if err := s.pass(ctx); err == nil {
			retry = firstRetry
			wait = s.pause()
		} else if ctx.Err() == nil {
			s.options.Logger.Error(err, "read a batch of objects from Buildkite", "retryAfter", retry.String())
			wait = min(retry, s.options.Interval)
			retry = min(2*retry, s.options.Interval)
		}

		s.sleep(ctx, wait)
	}

	return nil
}

// pause returns the time between two pages. It is zero before the first complete pass.
func (s *Snapshot[T]) pause() time.Duration {
	if s.pages == 0 {
		return 0
	}

	return s.options.Interval / time.Duration(s.pages)
}

func (s *Snapshot[T]) pass(ctx context.Context) error {
	start := s.options.Clock.Now()
	cursor := ""

	for pages := 1; ; pages++ {
		at := s.options.Clock.Now()

		page, err := s.page(ctx, cursor)
		if err != nil {
			return err
		}

		s.store(page.Objects, at)

		if page.Next == "" {
			s.finish(start, pages)

			return nil
		}

		if page.Next == cursor {
			return fmt.Errorf("the page after %q is the same page", cursor)
		}

		cursor = page.Next

		s.sleep(ctx, s.pause())
	}
}

// page reads one page, and waits when the share of the drift checks is used up.
func (s *Snapshot[T]) page(ctx context.Context, cursor string) (Page[T], error) {
	for {
		page, err := s.fetch(ctx, cursor)

		var limited *RateLimitedError
		if !errors.As(err, &limited) {
			return page, err
		}

		s.sleep(ctx, max(limited.RetryAfter, time.Second))

		if err := ctx.Err(); err != nil {
			return Page[T]{}, err
		}
	}
}

func (s *Snapshot[T]) store(objects []T, at time.Time) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	for _, object := range objects {
		s.entries[s.key(object)] = Reading[T]{Object: object, Found: true, At: at}
	}
}

// finish drops each object that the pass did not see.
func (s *Snapshot[T]) finish(start time.Time, pages int) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	for id, reading := range s.entries {
		if reading.At.Before(start) {
			delete(s.entries, id)
		}
	}

	s.complete = start
	s.pages = pages
}

func (s *Snapshot[T]) sleep(ctx context.Context, wait time.Duration) {
	if wait <= 0 {
		return
	}

	timer := s.options.Clock.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-timer.C():
	case <-ctx.Done():
	}
}
