// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package buildkite calls the Buildkite API for the operator.
//
// Every request goes through one transport. The transport adds the token, keeps the install within
// one rate budget, refuses the writes of a read-only client, and turns each refusal into an error
// that says if the request can have changed something.
package buildkite

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Khan/genqlient/graphql"
	"github.com/buildkite/go-buildkite/v5"
	"k8s.io/utils/clock"
)

const (
	defaultBaseURL    = "https://api.buildkite.com/"
	defaultGraphQLURL = "https://graphql.buildkite.com/v1"
	userAgent         = "bk-operator"

	// DefaultMaxDriftShare is the part of the API allowance that drift checks can use.
	DefaultMaxDriftShare = 0.5
)

// Options configures a Client.
type Options struct {
	// Organization is the slug of the organization that the install manages.
	Organization string
	// TokenFile holds the API token. The client reads it for each request, so a new token needs no
	// restart.
	TokenFile string
	// MaxDriftShare is the largest part of each allowance that drift checks use, above 0 and up to 1.
	// Zero means DefaultMaxDriftShare.
	MaxDriftShare float64
	// BaseURL and GraphQLURL replace the addresses of Buildkite, for a test.
	BaseURL, GraphQLURL string
	// Clock is the time source. Nil means the clock of the machine.
	Clock clock.PassiveClock
}

// Client calls the API of one Buildkite organization.
type Client struct {
	// REST serves the REST API.
	REST *buildkite.Client
	// GraphQL serves the queries that genqlient generates.
	GraphQL graphql.Client

	organization string
	readOnly     *Client
}

// New returns a client that can write.
func New(options Options) (*Client, error) {
	if options.Organization == "" {
		return nil, errors.New("the slug of the Buildkite organization is missing")
	}

	if options.TokenFile == "" {
		return nil, errors.New("the file of the Buildkite API token is missing")
	}

	share := options.MaxDriftShare
	if share == 0 {
		share = DefaultMaxDriftShare
	}

	// The form of this condition also refuses NaN.
	if !(share > 0 && share <= 1) {
		return nil, fmt.Errorf("the share of the drift checks is %v, and it has to be above 0 and up to 1", share)
	}

	base, err := parseBase(options.BaseURL, defaultBaseURL)
	if err != nil {
		return nil, err
	}

	endpoint, err := parseBase(options.GraphQLURL, defaultGraphQLURL)
	if err != nil {
		return nil, err
	}

	var now clock.PassiveClock = clock.RealClock{}
	if options.Clock != nil {
		now = options.Clock
	}

	budget := newBudget(now, share)

	telemetry, err := newTelemetry(budget)
	if err != nil {
		return nil, fmt.Errorf("create the metrics of the Buildkite client: %w", err)
	}

	writable := transport{
		next:      http.DefaultTransport,
		tokenFile: options.TokenFile,
		rest:      base,
		graphql:   endpoint,
		budget:    budget,
		telemetry: telemetry,
	}
	limited := writable
	limited.readOnly = true

	client, err := build(options.Organization, &writable)
	if err != nil {
		return nil, err
	}

	client.readOnly, err = build(options.Organization, &limited)
	if err != nil {
		return nil, err
	}

	client.readOnly.readOnly = client.readOnly

	return client, nil
}

func parseBase(text, standard string) (*url.URL, error) {
	if text == "" {
		text = standard
	}

	parsed, err := url.Parse(text)
	if err != nil {
		return nil, fmt.Errorf("parse the address of Buildkite: %w", err)
	}

	if parsed.Host == "" {
		return nil, fmt.Errorf("the address of Buildkite %q has no host", text)
	}

	return parsed, nil
}

func build(organization string, transport *transport) (*Client, error) {
	client := &http.Client{Transport: transport}

	rest, err := buildkite.NewClient(
		buildkite.WithHTTPClient(client),
		buildkite.WithBaseURL(transport.rest.String()),
		buildkite.WithUserAgent(userAgent),
		// The library would sleep on a 429, and it repeats a create. The caller requeues instead.
		buildkite.WithMaxRetries(0),
	)
	if err != nil {
		return nil, fmt.Errorf("create the REST client: %w", err)
	}

	return &Client{
		REST:         rest,
		GraphQL:      &graphQLClient{next: graphql.NewClient(transport.graphql.String(), client)},
		organization: organization,
	}, nil
}

// Organization returns the slug that the paths of the REST API need.
func (c *Client) Organization() string {
	return c.organization
}

// ReadOnly returns a client that shares the budget and refuses each write with ErrReadOnly.
func (c *Client) ReadOnly() *Client {
	return c.readOnly
}

// Call sends a request to a REST endpoint that the client library lacks. The path has no leading
// slash, such as "v2/organizations/example/portals". A nil in sends no body, and a nil out drops
// the response.
func (c *Client) Call(ctx context.Context, method, path string, in, out any) error {
	request, err := c.REST.NewRequest(ctx, method, path, in)
	if err != nil {
		return fmt.Errorf("create the request: %w", err)
	}

	_, err = c.REST.Do(request, out)

	return err
}

// graphQLClient tells the transport which operation a request holds, because each GraphQL request
// is a POST to one address.
type graphQLClient struct {
	next graphql.Client
}

func (g *graphQLClient) MakeRequest(ctx context.Context, request *graphql.Request, response *graphql.Response) error {
	ctx = context.WithValue(ctx, operationKey{}, operation{
		name: request.OpName,
		// genqlient writes one operation in each request, and starts with its type.
		query: strings.HasPrefix(strings.TrimSpace(request.Query), "query"),
	})

	err := g.next.MakeRequest(ctx, request, response)
	if len(response.Errors) == 0 {
		return err
	}

	messages := make([]string, 0, len(response.Errors))
	for _, one := range response.Errors {
		messages = append(messages, one.Message)
	}

	return &GraphQLError{Operation: request.OpName, Messages: redactAll(ctx, messages)}
}
