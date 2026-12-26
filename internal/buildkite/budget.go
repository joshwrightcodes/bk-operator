// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"k8s.io/utils/clock"
)

// ErrOverBudget is the refusal of a request that costs more than its class can ever use. A smaller
// page solves it, and a retry does not.
var ErrOverBudget = errors.New("the request costs more than the budget allows for its class")

// maxInFlight is how many requests the operator sends at the same time. A request over this number
// waits, and the highest class goes first.
const maxInFlight = 8

// api names the two allowances, which Buildkite counts separately.
type api string

const (
	apiREST    api = "rest"
	apiGraphQL api = "graphql"
)

// A window is one limit of Buildkite: a number of requests or points in a period.
type window struct {
	scope string
	// prefix starts the names of the headers of this limit.
	prefix    string
	limit     int
	remaining int
	// reset is the end of the period. It is zero until a response of the period says it.
	reset time.Time
}

// allowance holds the limits of one API.
type allowance struct {
	period  time.Duration
	windows []*window
	// reserved is the cost of the requests that have no response yet.
	reserved int
	// drift holds what the drift checks used in the last period. It slides, so no period of Buildkite
	// has more than the share, wherever that period starts.
	drift []*use
}

type use struct {
	at   time.Time
	cost int
}

// lease is the right to send one request.
type lease struct {
	call call
	cost int
	use  *use
}

// budget orders the requests of the install, and keeps them within the limits of Buildkite.
type budget struct {
	clock clock.PassiveClock
	share float64

	mutex      sync.Mutex
	allowances map[api]*allowance
	// costs holds the last cost of each GraphQL operation.
	costs    map[string]int
	inFlight int
	waiting  [classes][]chan struct{}
}

func newBudget(now clock.PassiveClock, share float64) *budget {
	// These are the default limits. The headers of each response replace them.
	return &budget{
		clock: now,
		share: share,
		costs: map[string]int{},
		allowances: map[api]*allowance{
			apiREST:    newAllowance(time.Minute, 50, 200),
			apiGraphQL: newAllowance(5*time.Minute, 5_000, 20_000),
		},
	}
}

func newAllowance(period time.Duration, user, organization int) *allowance {
	return &allowance{period: period, windows: []*window{
		{scope: "user", prefix: "RateLimit-User-", limit: user, remaining: user},
		{scope: "organization", prefix: "RateLimit-", limit: organization, remaining: organization},
	}}
}

// acquire waits for a free place, and then checks the allowance. It never waits for a new period,
// because that would block a worker of the controller. A request that does not fit gets a
// RateLimitedError. Zero points means that the caller does not know the cost.
func (b *budget) acquire(ctx context.Context, call call, points int) (*lease, error) {
	if err := b.enter(ctx, call.class); err != nil {
		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	}

	b.mutex.Lock()
	defer b.mutex.Unlock()

	cost := 1
	if call.api == apiGraphQL {
		if points <= 0 {
			points = b.costs[call.name]
		}

		cost = max(1, points)
	}

	lease := &lease{call: call, cost: cost}
	if err := b.reserve(lease); err != nil {
		b.leave()

		return nil, err
	}

	return lease, nil
}

// enter takes one of the places for requests in flight.
func (b *budget) enter(ctx context.Context, class Class) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	b.mutex.Lock()

	// A place is free only if nobody waits, because leave hands a place on.
	if b.inFlight < maxInFlight {
		b.inFlight++
		b.mutex.Unlock()

		return nil
	}

	turn := make(chan struct{})
	b.waiting[class] = append(b.waiting[class], turn)
	b.mutex.Unlock()

	select {
	case <-turn:
		return nil
	case <-ctx.Done():
	}

	b.mutex.Lock()
	defer b.mutex.Unlock()

	if at := slices.Index(b.waiting[class], turn); at >= 0 {
		b.waiting[class] = slices.Delete(b.waiting[class], at, at+1)
	} else {
		// The place came at the same moment, so it goes to the next request.
		b.leave()
	}

	return ctx.Err()
}

// leave gives the place to the oldest request of the highest class. The caller holds the mutex.
func (b *budget) leave() {
	for class := classes - 1; class >= 0; class-- {
		if queue := b.waiting[class]; len(queue) > 0 {
			b.waiting[class] = queue[1:]
			close(queue[0])

			return
		}
	}

	b.inFlight--
}

// reserve takes the cost from the allowance, or says when it fits. The caller holds the mutex.
func (b *budget) reserve(lease *lease) error {
	now := b.clock.Now()
	allowance := b.allowances[lease.call.api]
	allowance.advance(now)

	var wait time.Duration

	for _, window := range allowance.windows {
		if lease.cost > window.limit {
			return fmt.Errorf("%w: %w", errNotSent, ErrOverBudget)
		}

		if lease.cost > window.remaining-allowance.reserved {
			wait = max(wait, window.wait(now, allowance.period))
		}
	}

	if lease.call.class == ClassDrift {
		after, err := allowance.waitForDrift(now, lease.cost, b.share)
		if err != nil {
			return err
		}

		wait = max(wait, after)
	}

	if wait > 0 {
		return &RateLimitedError{RetryAfter: wait}
	}

	allowance.reserved += lease.cost

	if lease.call.class == ClassDrift {
		lease.use = &use{at: now, cost: lease.cost}
		allowance.drift = append(allowance.drift, lease.use)
	}

	return nil
}

// settle replaces the expected cost by the real one, and reads the headers of the response. The
// header is nil if no response came.
func (b *budget) settle(lease *lease, header http.Header, cost int) {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	now := b.clock.Now()
	allowance := b.allowances[lease.call.api]
	allowance.advance(now)
	allowance.reserved -= lease.cost

	if lease.use != nil {
		// A drift check counts from its end, because Buildkite counts the points of a query then.
		lease.use.at, lease.use.cost = now, cost
		allowance.drift = slices.DeleteFunc(allowance.drift, func(one *use) bool { return one == lease.use })
		allowance.drift = append(allowance.drift, lease.use)
	}

	if lease.call.api == apiGraphQL && header != nil {
		b.costs[lease.call.name] = cost
	}

	for _, window := range allowance.windows {
		if !window.read(now, header) {
			window.remaining = max(0, window.remaining-cost)
		}
	}

	b.leave()
}

// exhaust closes the allowance after a 429, and returns the time until it opens. A 429 can come
// without the usual headers, so the body and the period are the next sources.
func (b *budget) exhaust(name api, header http.Header, reset float64) time.Duration {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	now := b.clock.Now()
	allowance := b.allowances[name]

	var wait time.Duration

	for _, window := range allowance.windows {
		if window.remaining == 0 && window.reset.After(now) {
			wait = max(wait, window.reset.Sub(now))
		}
	}

	if wait > 0 {
		return wait
	}

	seconds, err := strconv.Atoi(header.Get("Retry-After"))

	switch {
	case err == nil && seconds > 0:
		wait = time.Duration(seconds) * time.Second
	case reset > 0:
		wait = time.Duration(math.Ceil(reset)) * time.Second
	default:
		wait = allowance.period
	}

	// Nothing says which limit was hit. The one of the user is the smaller one.
	wait = min(wait, allowance.period)
	allowance.windows[0].remaining = 0
	allowance.windows[0].reset = now.Add(wait)

	return wait
}

// advance starts a new period where the old one ended, and forgets old drift checks.
func (a *allowance) advance(now time.Time) {
	for _, window := range a.windows {
		if !window.reset.IsZero() && !now.Before(window.reset) {
			window.remaining = window.limit
			window.reset = time.Time{}
		}
	}

	a.drift = slices.DeleteFunc(a.drift, func(one *use) bool { return !now.Before(one.at.Add(a.period)) })
}

// waitForDrift returns the time until a drift check with this cost fits in the share.
func (a *allowance) waitForDrift(now time.Time, cost int, share float64) (time.Duration, error) {
	limit := math.MaxInt
	for _, window := range a.windows {
		limit = min(limit, int(share*float64(window.limit)))
	}

	if cost > limit {
		return 0, fmt.Errorf("%w: %w", errNotSent, ErrOverBudget)
	}

	used := cost
	for _, one := range a.drift {
		used += one.cost
	}

	var wait time.Duration

	for _, one := range a.drift {
		if used <= limit {
			break
		}

		used -= one.cost
		wait = max(wait, one.at.Add(a.period).Sub(now))
	}

	return wait, nil
}

func (w *window) wait(now time.Time, period time.Duration) time.Duration {
	if w.reset.IsZero() {
		return period
	}

	return w.reset.Sub(now)
}

// read takes the state from the headers of a response, and reports if they were there.
func (w *window) read(now time.Time, header http.Header) bool {
	limit, err := strconv.Atoi(header.Get(w.prefix + "Limit"))
	if err != nil || limit <= 0 {
		return false
	}

	remaining, err := strconv.Atoi(header.Get(w.prefix + "Remaining"))
	if err != nil {
		return false
	}

	seconds, err := strconv.Atoi(header.Get(w.prefix + "Reset"))
	if err != nil {
		return false
	}

	reset := now.Add(time.Duration(seconds) * time.Second)

	// Responses can arrive in another order, so within one period the lowest number is the newest.
	// The header has whole seconds, so the same period can end up to a second apart.
	if w.reset.IsZero() || limit != w.limit || reset.After(w.reset.Add(time.Second)) {
		w.remaining = remaining
		w.reset = reset
	} else {
		w.remaining = min(w.remaining, remaining)
	}

	w.limit = limit

	return true
}

// level is the state of one limit, for the metrics.
type level struct {
	api              api
	scope            string
	limit, remaining int
}

func (b *budget) levels() []level {
	b.mutex.Lock()
	defer b.mutex.Unlock()

	now := b.clock.Now()

	var levels []level

	for _, name := range []api{apiREST, apiGraphQL} {
		allowance := b.allowances[name]
		allowance.advance(now)

		for _, window := range allowance.windows {
			levels = append(levels, level{
				api: name, scope: window.scope, limit: window.limit, remaining: window.remaining,
			})
		}
	}

	return levels
}
