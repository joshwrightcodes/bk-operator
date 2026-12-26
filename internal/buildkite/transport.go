// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// requestTimeout covers one request with its body, but not the wait in the budget.
	requestTimeout = time.Minute
	// maxBody is the largest response that the client reads. A page of 100 pipelines with their steps
	// is far below it.
	maxBody = 64 << 20
)

// transport is the only way to Buildkite. It returns an error for each response that is not a
// success, which http.RoundTripper advises against. The client libraries offer no other place that
// covers REST and GraphQL, and that stops them from a retry.
type transport struct {
	next          http.RoundTripper
	tokenFile     string
	rest, graphql *url.URL
	budget        *budget
	telemetry     *telemetry
	readOnly      bool
}

func (t *transport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil {
		// A RoundTripper closes the body also when it sends nothing. The second close does no harm.
		defer func() { _ = request.Body.Close() }()
	}

	call, err := t.describe(request)
	if err != nil {
		return nil, err
	}

	if t.readOnly && call.write {
		return nil, ErrReadOnly
	}

	ctx := request.Context()

	lease, err := t.wait(ctx, call)
	if err != nil {
		return nil, err
	}

	// The token is read after the wait, so that it is the current one.
	token, err := t.token()
	if err != nil {
		t.budget.settle(lease, nil, 0)

		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	}

	return t.send(ctx, request, call, lease, token)
}

// call is what the budget and the telemetry need to know of a request.
type call struct {
	api   api
	class Class
	name  string
	write bool
}

func (t *transport) describe(request *http.Request) (call, error) {
	class := classOf(request.Context())

	if *request.URL == *t.graphql {
		// A request without an operation did not come through Client.GraphQL, so it can be a mutation.
		operation, _ := request.Context().Value(operationKey{}).(operation)

		return call{api: apiGraphQL, class: class, name: operation.name, write: !operation.query}, nil
	}

	// The token goes to Buildkite only, also when a response held the address of another host.
	if request.URL.Scheme != t.rest.Scheme || request.URL.Host != t.rest.Host {
		return call{}, fmt.Errorf("%w: %s is not the address of Buildkite", errNotSent, request.URL.Host)
	}

	read := request.Method == http.MethodGet || request.Method == http.MethodHead

	return call{api: apiREST, class: class, name: request.Method, write: !read}, nil
}

func (t *transport) wait(ctx context.Context, call call) (*lease, error) {
	ctx, span := t.telemetry.startWait(ctx, call)
	defer span.End()

	points, _ := ctx.Value(pointsKey{}).(int)

	lease, err := t.budget.acquire(ctx, call, points)
	if err != nil {
		t.telemetry.refused(ctx, span, call, err)

		return nil, err
	}

	return lease, nil
}

func (t *transport) token() (string, error) {
	text, err := os.ReadFile(t.tokenFile)
	if err != nil {
		return "", fmt.Errorf("read the Buildkite API token: %w", err)
	}

	token := strings.TrimSpace(string(text))
	if token == "" {
		return "", errors.New("the file of the Buildkite API token is empty")
	}

	return token, nil
}

func (t *transport) send(
	ctx context.Context, request *http.Request, call call, lease *lease, token string,
) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	ctx, span := t.telemetry.startRequest(ctx, call)
	defer span.End()

	sent := request.Clone(ctx)
	sent.Header.Set("Authorization", "Bearer "+token)
	sent.Header.Set("User-Agent", userAgent)

	response, body, err := t.exchange(sent)
	if err != nil {
		// Buildkite can have counted the request, so the budget keeps its cost.
		t.budget.settle(lease, nil, lease.cost)
		t.telemetry.finished(ctx, span, call, 0, lease.cost, err)

		return nil, err
	}

	recordDate(ctx, response.Header)

	cost := lease.cost
	if actual, err := strconv.Atoi(response.Header.Get("RateLimit-Complexity-Actual")); err == nil && call.api == apiGraphQL {
		cost = actual
	}

	t.budget.settle(lease, response.Header, cost)

	err = t.check(WithSecrets(ctx, token), call, response, body)
	t.telemetry.finished(ctx, span, call, response.StatusCode, cost, err)

	if err != nil {
		return nil, err
	}

	response.Request = request
	response.Body = io.NopCloser(bytes.NewReader(body))

	return response, nil
}

// exchange reads the whole body, so that the timeout and the lease cover it.
func (t *transport) exchange(request *http.Request) (*http.Response, []byte, error) {
	response, err := t.next.RoundTrip(request)
	if err != nil {
		return nil, nil, fmt.Errorf("send the request to Buildkite: %w", err)
	}

	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read the response of Buildkite: %w", err)
	}

	if len(body) > maxBody {
		return nil, nil, fmt.Errorf("the response of Buildkite is larger than %d bytes", maxBody)
	}

	return response, body, nil
}

func (t *transport) check(ctx context.Context, call call, response *http.Response, body []byte) error {
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}

	refusal := parseRefusal(body)

	if response.StatusCode == http.StatusTooManyRequests {
		return &RateLimitedError{RetryAfter: t.budget.exhaust(call.api, response.Header, refusal.Reset)}
	}

	return &APIError{
		Status:  response.StatusCode,
		Message: truncate(redact(ctx, refusal.reason(response.StatusCode))),
	}
}
