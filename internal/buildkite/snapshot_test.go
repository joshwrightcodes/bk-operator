// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	library "github.com/buildkite/go-buildkite/v5"
	"github.com/go-logr/logr"

	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

type object struct{ id, value string }

func newSnapshot(t *testing.T, fetch buildkite.PageFunc[object]) *buildkite.Snapshot[object] {
	t.Helper()

	snapshot, err := buildkite.NewSnapshot(
		buildkite.SnapshotOptions{Interval: time.Hour, Logger: logr.Discard()},
		func(o object) string { return o.id }, fetch)
	if err != nil {
		t.Fatal(err)
	}

	return snapshot
}

// run runs the snapshot in the bubble of the test, and returns when it waits.
func run(t *testing.T, snapshot *buildkite.Snapshot[object]) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)

	go func() { done <- snapshot.Run(ctx) }()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	synctest.Wait()
}

func TestASnapshotNeverAnswersWithAnOldReading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var objects atomic.Pointer[[]object]

		objects.Store(&[]object{{"a", "1"}, {"b", "1"}})

		snapshot := newSnapshot(t, func(context.Context, string) (buildkite.Page[object], error) {
			time.Sleep(time.Second) // the time of the request

			return buildkite.Page[object]{Objects: *objects.Load()}, nil
		})

		begin := time.Now()
		before := begin.Add(-time.Nanosecond)

		if _, ok := snapshot.Lookup("a", time.Time{}); ok {
			t.Error("an empty snapshot answered")
		}

		run(t, snapshot)
		time.Sleep(2 * time.Second)

		if reading, ok := snapshot.Lookup("a", before); !ok || !reading.Found || reading.Object.value != "1" || !reading.At.Equal(begin) {
			t.Errorf("the reading is %+v, %t", reading, ok)
		}

		if reading, ok := snapshot.Lookup("c", before); !ok || reading.Found {
			t.Errorf("a missing object gives %+v, %t", reading, ok)
		}

		// A write that ended while the page was on its way.
		written := begin.Add(500 * time.Millisecond)
		for _, id := range []string{"a", "c"} {
			if _, ok := snapshot.Lookup(id, written); ok {
				t.Errorf("the snapshot answered for %s with a reading from before the write", id)
			}
		}

		objects.Store(&[]object{{"a", "2"}})

		time.Sleep(time.Hour + 2*time.Second)

		if reading, ok := snapshot.Lookup("a", written); !ok || reading.Object.value != "2" {
			t.Errorf("the next reading is %+v, %t", reading, ok)
		}

		if reading, ok := snapshot.Lookup("b", written); !ok || reading.Found {
			t.Errorf("the deleted object gives %+v, %t", reading, ok)
		}
	})
}

func TestASnapshotSpreadsItsPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()

		var reads []time.Duration

		run(t, newSnapshot(t, func(_ context.Context, cursor string) (buildkite.Page[object], error) {
			reads = append(reads, time.Since(begin))
			number, _ := strconv.Atoi(cursor)

			if number == 3 {
				return buildkite.Page[object]{}, nil
			}

			return buildkite.Page[object]{Next: strconv.Itoa(number + 1)}, nil
		}))
		time.Sleep(time.Hour + time.Minute)
		synctest.Wait()

		want := fmt.Sprint([]time.Duration{0, 0, 0, 0, 15 * time.Minute, 30 * time.Minute, 45 * time.Minute, time.Hour})
		if got := fmt.Sprint(reads); got != want {
			t.Errorf("the reads were at %s, not at %s", got, want)
		}
	})
}

func TestASnapshotContinuesAfterAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begin := time.Now()
		answers := []error{nil, &buildkite.RateLimitedError{RetryAfter: 40 * time.Second}, nil, errors.New("no"), errors.New("no")}

		var reads []string

		snapshot := newSnapshot(t, func(_ context.Context, cursor string) (buildkite.Page[object], error) {
			reads = append(reads, fmt.Sprintf("%q at %s", cursor, time.Since(begin)))

			if len(answers) > 0 {
				err := answers[0]
				answers = answers[1:]

				if err != nil {
					return buildkite.Page[object]{}, err
				}
			}

			if cursor == "same" {
				return buildkite.Page[object]{Next: "same"}, nil
			}

			return buildkite.Page[object]{Objects: []object{{id: "a"}}, Next: "same"}, nil
		})
		run(t, snapshot)
		time.Sleep(3 * time.Minute)
		synctest.Wait()

		// The limit repeats the page. An error, or a page that points to itself, starts a new pass after
		// 30 seconds, 1 minute, and so on.
		want := fmt.Sprint([]string{
			`"" at 0s`, `"same" at 0s`, `"same" at 40s`, `"" at 1m10s`, `"" at 2m10s`,
		})
		if got := fmt.Sprint(reads); got != want {
			t.Errorf("the reads were %s, not %s", got, want)
		}

		if _, ok := snapshot.Lookup("b", time.Time{}); ok {
			t.Error("an incomplete pass reported a missing object")
		}
	})
}

func TestNewSnapshotNeedsAnInterval(t *testing.T) {
	if _, err := buildkite.NewSnapshot[object](buildkite.SnapshotOptions{}, nil, nil); err == nil {
		t.Error("an interval of 0 is accepted")
	}
}

func TestASnapshotReadsTwoThousandObjectsInTwentyRequests(t *testing.T) {
	client, server, now := newClient(t, fakebuildkite.Options{})
	last := ""

	for i := range 2000 {
		last = server.AddCluster(fakebuildkite.Cluster{Name: strconv.Itoa(i)}).ID
	}

	snapshot, err := buildkite.NewSnapshot(
		buildkite.SnapshotOptions{Interval: time.Hour, Clock: now, Logger: logr.Discard()},
		func(cluster library.Cluster) string { return cluster.ID },
		buildkite.RESTPages(func(ctx context.Context, options library.ListOptions) ([]library.Cluster, *library.Response, error) {
			return client.REST.Clusters.List(ctx, client.Organization(), &library.ClustersListOptions{ListOptions: options})
		}))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)

	go func() { done <- snapshot.Run(ctx) }()

	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		if reading, ok := snapshot.Lookup(last, start.Add(-time.Second)); ok {
			if !reading.Found || reading.Object.Name != "1999" {
				t.Errorf("the last cluster is %+v", reading)
			}

			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the pass did not end")
		}
	}

	cancel()

	if err := <-done; err != nil {
		t.Error(err)
	}

	if requests := len(server.Requests()); requests != 20 {
		t.Errorf("the pass used %d requests, not 20", requests)
	}
}
