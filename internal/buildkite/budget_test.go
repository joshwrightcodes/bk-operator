// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	testingclock "k8s.io/utils/clock/testing"
)

func testBudget(t *testing.T) (*budget, *testingclock.FakePassiveClock) {
	t.Helper()

	now := testingclock.NewFakePassiveClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))

	return newBudget(now, 0.5), now
}

func headers(limit, remaining, reset int) http.Header {
	header := http.Header{}
	header.Set("RateLimit-User-Limit", strconv.Itoa(limit))
	header.Set("RateLimit-User-Remaining", strconv.Itoa(remaining))
	header.Set("RateLimit-User-Reset", strconv.Itoa(reset))

	return header
}

// spend sends requests until the budget refuses one, and returns how many it sent.
func spend(t *testing.T, b *budget, class Class) (int, time.Duration) {
	t.Helper()

	for sent := 0; ; sent++ {
		lease, err := b.acquire(t.Context(), call{api: apiREST, class: class}, 0)

		var limited *RateLimitedError
		if errors.As(err, &limited) {
			return sent, limited.RetryAfter
		}

		if err != nil {
			t.Fatal(err)
		}

		b.settle(lease, nil, 1)
	}
}

func TestDriftChecksStopAtTheirShare(t *testing.T) {
	b, now := testBudget(t)

	if sent, wait := spend(t, b, ClassDrift); sent != 25 || wait != time.Minute {
		t.Errorf("the drift checks sent %d requests, and wait %s", sent, wait)
	}

	if sent, _ := spend(t, b, ClassChange); sent != 25 {
		t.Errorf("the changes sent %d requests, not the other half", sent)
	}

	// Buildkite starts a new period, but the last minute already has 25 drift checks.
	now.SetTime(now.Now().Add(30 * time.Second))
	lease, err := b.acquire(t.Context(), call{api: apiGraphQL, class: ClassChange}, 1)
	if err != nil {
		t.Fatal(err)
	}

	b.settle(lease, nil, 1)
	b.allowances[apiREST].windows[0].remaining = 50

	if sent, wait := spend(t, b, ClassDrift); sent != 0 || wait != 30*time.Second {
		t.Errorf("the drift checks sent %d requests, and wait %s", sent, wait)
	}

	now.SetTime(now.Now().Add(30 * time.Second))

	if sent, _ := spend(t, b, ClassDrift); sent != 25 {
		t.Errorf("the drift checks sent %d requests in the next minute", sent)
	}
}

func TestTheBudgetFollowsTheHeaders(t *testing.T) {
	b, now := testBudget(t)

	answer := func(header http.Header) {
		t.Helper()

		lease, err := b.acquire(t.Context(), call{api: apiREST, class: ClassChange}, 0)
		if err != nil {
			t.Fatal(err)
		}

		b.settle(lease, header, 1)
	}

	remaining := func() int { return b.levels()[0].remaining }

	answer(headers(100, 90, 40))
	answer(headers(100, 95, 40)) // an older response that arrives late

	if got := remaining(); got != 90 {
		t.Errorf("%d requests remain, not 90", got)
	}

	// Another tool of the same user used the rest.
	answer(headers(100, 0, 40))

	if sent, wait := spend(t, b, ClassChange); sent != 0 || wait != 40*time.Second {
		t.Errorf("sent %d requests, and wait %s", sent, wait)
	}

	now.SetTime(now.Now().Add(40 * time.Second))

	if got := remaining(); got != 100 {
		t.Errorf("%d requests remain in the new period, not 100", got)
	}

	answer(headers(100, 99, 60))
	now.SetTime(now.Now().Add(10 * time.Second))
	answer(headers(100, 99, 60)) // Buildkite started another period earlier than expected

	if got := remaining(); got != 99 {
		t.Errorf("%d requests remain, not 99", got)
	}
}

func TestRequestsInFlightCount(t *testing.T) {
	b, _ := testBudget(t)
	b.allowances[apiREST].windows[0].remaining = 1

	lease, err := b.acquire(t.Context(), call{api: apiREST, class: ClassChange}, 0)
	if err != nil {
		t.Fatal(err)
	}

	if sent, _ := spend(t, b, ClassChange); sent != 0 {
		t.Error("two requests used the last place of the allowance")
	}

	b.settle(lease, nil, 0)

	if sent, _ := spend(t, b, ClassChange); sent != 1 {
		t.Error("the unused cost did not come back")
	}
}

func TestTheHighestClassGoesFirst(t *testing.T) {
	b, _ := testBudget(t)

	leases := make([]*lease, 0, maxInFlight)

	for range maxInFlight {
		lease, err := b.acquire(t.Context(), call{api: apiREST, class: ClassChange}, 0)
		if err != nil {
			t.Fatal(err)
		}

		leases = append(leases, lease)
	}

	waiting := func() (total int) {
		b.mutex.Lock()
		defer b.mutex.Unlock()

		for _, queue := range b.waiting {
			total += len(queue)
		}

		return total
	}
	order := make(chan Class)

	for i, class := range []Class{ClassDrift, ClassChange, ClassRecovery} {
		go func() {
			lease, err := b.acquire(context.Background(), call{api: apiREST, class: class}, 0)
			if err != nil {
				t.Error(err)
			}

			order <- class
			b.settle(lease, nil, 1)
		}()

		for waiting() != i+1 {
			time.Sleep(time.Millisecond)
		}
	}

	// A request that gives up leaves the queue.
	ctx, cancel := context.WithCancel(t.Context())
	gone := make(chan error)

	go func() {
		_, err := b.acquire(ctx, call{api: apiREST, class: ClassRecovery}, 0)
		gone <- err
	}()

	for waiting() != 4 {
		time.Sleep(time.Millisecond)
	}

	cancel()

	if err := <-gone; !errors.Is(err, context.Canceled) || OutcomeOf(err) != OutcomeNothing {
		t.Errorf("the cancelled request gives %v", err)
	}

	b.settle(leases[0], nil, 1)

	for _, want := range []Class{ClassRecovery, ClassChange, ClassDrift} {
		if got := <-order; got != want {
			t.Errorf("%s went before %s", got, want)
		}
	}
}

func TestAQueryUsesItsExpectedCost(t *testing.T) {
	b, _ := testBudget(t)
	drift := call{api: apiGraphQL, class: ClassDrift, name: "Pipelines"}

	if _, err := b.acquire(t.Context(), drift, 2501); !errors.Is(err, ErrOverBudget) {
		t.Errorf("a query over the share gives %v", err)
	}

	if _, err := b.acquire(t.Context(), call{api: apiGraphQL, class: ClassChange}, 5001); !errors.Is(err, ErrOverBudget) {
		t.Errorf("a query over the limit gives %v", err)
	}

	lease, err := b.acquire(t.Context(), drift, 2000)
	if err != nil {
		t.Fatal(err)
	}

	b.settle(lease, http.Header{}, 1300)

	// The budget now knows the real cost, and a second query of 1,300 points does not fit.
	var limited *RateLimitedError
	if _, err := b.acquire(t.Context(), drift, 0); !errors.As(err, &limited) {
		t.Errorf("the second query gives %v", err)
	}

	if _, err := b.acquire(t.Context(), drift, 1200); err != nil {
		t.Errorf("a smaller query gives %v", err)
	}
}

func TestA429ClosesTheAllowance(t *testing.T) {
	retry := http.Header{}
	retry.Set("Retry-After", "7")

	for name, test := range map[string]struct {
		settled, header http.Header
		reset           float64
		want            time.Duration
	}{
		"headers of the limit": {headers(50, 0, 12), http.Header{}, 0, 12 * time.Second},
		"Retry-After":          {nil, retry, 0, 7 * time.Second},
		"body":                 {nil, http.Header{}, 8.2, 9 * time.Second},
		"nothing":              {nil, http.Header{}, 0, time.Minute},
		"too long":             {nil, http.Header{}, 1e6, time.Minute},
	} {
		b, _ := testBudget(t)

		lease, err := b.acquire(t.Context(), call{api: apiREST, class: ClassChange}, 0)
		if err != nil {
			t.Fatal(err)
		}

		b.settle(lease, test.settled, 1)

		if got := b.exhaust(apiREST, test.header, test.reset); got != test.want {
			t.Errorf("%s: the wait is %s, not %s", name, got, test.want)
		}

		if sent, wait := spend(t, b, ClassRecovery); sent != 0 || wait != test.want {
			t.Errorf("%s: sent %d requests, and wait %s", name, sent, wait)
		}
	}
}
