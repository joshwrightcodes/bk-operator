// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package fakebuildkite is a Buildkite API in memory, for tests. It holds one organization.
//
// The shared part is in this file: the token, the rate limits, the faults, and the record of the
// requests. Each family of objects has its own file.
package fakebuildkite

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"k8s.io/utils/clock"
)

const (
	// DefaultToken is the token that the fake accepts if the options name none.
	DefaultToken = "fake-token"
	// DefaultOrganization is the slug of the organization if the options name none.
	DefaultOrganization = "example"

	graphQLPath = "/graphql"
)

// Options configures the fake.
type Options struct {
	// Organization is the slug of the organization.
	Organization string
	// Token is the accepted API token. SetTokens changes it later.
	Token string
	// Limits are the rate limits. The zero value means the default limits of Buildkite.
	Limits Limits
	// Clock is the time source of the limits, the Date header, and the objects. Nil means the clock of
	// the machine.
	Clock clock.PassiveClock
}

// Limits are the rate limits of the API: REST requests in a minute, and GraphQL points in 5 minutes.
type Limits struct {
	UserRequests, OrganizationRequests int
	UserPoints, OrganizationPoints     int
}

// DefaultLimits returns the limits that Buildkite documents for a new organization.
func DefaultLimits() Limits {
	return Limits{UserRequests: 50, OrganizationRequests: 200, UserPoints: 5_000, OrganizationPoints: 20_000}
}

// Unlimited returns limits that no test reaches.
func Unlimited() Limits {
	return Limits{
		UserRequests: 1_000_000, OrganizationRequests: 1_000_000,
		UserPoints: 1_000_000, OrganizationPoints: 1_000_000,
	}
}

// Request is a request that the fake received.
type Request struct {
	Method, Path string
	// Operation is the name of a GraphQL operation. It is empty for REST.
	Operation string
	// Write is true for a REST method other than GET, and for a GraphQL mutation.
	Write bool
	Body  string
	// Token is the token of the request.
	Token string
	// Status is the status of the response, or 0 if a fault closed the connection.
	Status int
	At     time.Time
}

// Fault changes the answer to the requests that it matches.
type Fault struct {
	// Method, Path, and Operation select the requests. An empty one matches all. Path is a pattern of
	// path.Match, and Operation is the name of a GraphQL operation.
	Method, Path, Operation string
	// AfterEffect applies the request before the fault. Otherwise the request changes nothing.
	AfterEffect bool
	// Status and Message are the answer. A Status of 0 closes the connection without an answer.
	Status  int
	Message string
	// Times is how many requests get the fault. Zero means one, and a negative number means all.
	Times int
}

func (f *Fault) matches(request Request) bool {
	if f.Path != "" {
		if ok, err := path.Match(f.Path, request.Path); err != nil || !ok {
			return false
		}
	}

	return (f.Method == "" || f.Method == request.Method) &&
		(f.Operation == "" || f.Operation == request.Operation)
}

// GraphQLHandler answers one GraphQL operation. It returns the data and the cost in points. It can
// return data and errors together, as Buildkite can.
type GraphQLHandler func(variables json.RawMessage) (data any, points int, errors []string)

// Fake is the API. It is an http.Handler, so it can also run in a program of its own. The REST API is
// at the root, and GraphQL is at /graphql.
type Fake struct {
	clock clock.PassiveClock
	rest  *http.ServeMux

	// mutex covers everything below. A handler runs with the mutex held.
	mutex        sync.Mutex
	organization Organization
	tokens       []string
	operations   map[string]GraphQLHandler
	faults       []*Fault
	requests     []Request
	limits       map[string]*limit
	clusters     []*Cluster
}

// NewHandler returns a fake without a server.
func NewHandler(options Options) *Fake {
	if options.Clock == nil {
		options.Clock = clock.RealClock{}
	}

	if options.Token == "" {
		options.Token = DefaultToken
	}

	if options.Organization == "" {
		options.Organization = DefaultOrganization
	}

	if options.Limits == (Limits{}) {
		options.Limits = DefaultLimits()
	}

	fake := &Fake{
		clock:      options.Clock,
		rest:       http.NewServeMux(),
		tokens:     []string{options.Token},
		operations: map[string]GraphQLHandler{},
		limits:     newLimits(options.Limits),
	}
	fake.registerOrganization(options.Organization)
	fake.registerClusters()

	return fake
}

// Server is a fake that a test started.
type Server struct {
	*Fake
	// URL is the address of the REST API, and GraphQLURL is the address of the GraphQL API.
	URL, GraphQLURL string
	// TokenFile holds the token, as the operator reads it.
	TokenFile string
}

// New starts a fake that ends with the test.
func New(t testing.TB, options Options) *Server {
	t.Helper()

	fake := NewHandler(options)
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(fake.tokens[0]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return &Server{Fake: fake, URL: server.URL + "/", GraphQLURL: server.URL + graphQLPath, TokenFile: file}
}

// SetTokens replaces the accepted tokens, so a test can rotate or revoke one.
func (f *Fake) SetTokens(tokens ...string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.tokens = slices.Clone(tokens)
}

// Inject adds a fault. The first fault that matches a request applies.
func (f *Fake) Inject(fault Fault) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	if fault.Times == 0 {
		fault.Times = 1
	}

	f.faults = append(f.faults, &fault)
}

// ClearFaults removes every fault.
func (f *Fake) ClearFaults() {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.faults = nil
}

// Requests returns the requests so far, in order.
func (f *Fake) Requests() []Request {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	return slices.Clone(f.requests)
}

// Writes returns the requests that could change something, in order.
func (f *Fake) Writes() []Request {
	return slices.DeleteFunc(f.Requests(), func(request Request) bool { return !request.Write })
}

// HandleGraphQL adds an operation. The fake knows no schema, because genqlient already checks each
// query against it. The handler runs with the state locked.
func (f *Fake) HandleGraphQL(name string, handler GraphQLHandler) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	f.operations[name] = handler
}

type graphQLRequest struct {
	Query         string          `json:"query"`
	OperationName string          `json:"operationName"`
	Variables     json.RawMessage `json:"variables"`
}

// ServeHTTP answers one request. It serves the requests one after the other.
func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return // the client went away
	}

	r.Body = io.NopCloser(bytes.NewReader(body))

	request := Request{
		Method: r.Method, Path: r.URL.Path, Body: string(body),
		Write: r.Method != http.MethodGet && r.Method != http.MethodHead,
		Token: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
	}

	var operation graphQLRequest

	graphQL := r.URL.Path == graphQLPath
	if graphQL {
		_ = json.Unmarshal(body, &operation) // a wrong body has no operation, and is refused below
		request.Operation = operation.OperationName
		request.Write = !strings.HasPrefix(strings.TrimSpace(operation.Query), "query")
	}

	f.mutex.Lock()
	defer f.mutex.Unlock()

	request.At = f.clock.Now()
	answer := f.answer(request, r, operation, graphQL)

	request.Status = answer.Code
	f.requests = append(f.requests, request)

	if answer.Code == 0 {
		panic(http.ErrAbortHandler) // closes the connection without an answer
	}

	maps.Copy(w.Header(), answer.Header())
	w.Header().Set("Date", request.At.UTC().Format(http.TimeFormat))
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes())
}

// answer returns the response to a request. Its code is 0 if the connection has to close.
func (f *Fake) answer(
	request Request, r *http.Request, operation graphQLRequest, graphQL bool,
) *httptest.ResponseRecorder {
	answer := httptest.NewRecorder()

	if !slices.Contains(f.tokens, request.Token) {
		refuse(answer, http.StatusUnauthorized, "Authentication required. Please supply a valid API Access Token")

		return answer
	}

	user, organization := f.limits["rest_user"], f.limits["rest"]
	if graphQL {
		user, organization = f.limits["graphql_user"], f.limits["graphql"]
	}

	for _, limit := range []*limit{user, organization} {
		limit.advance(request.At)

		if limit.used >= limit.size {
			user.write(answer.Header(), request.At)
			organization.write(answer.Header(), request.At)
			reply(answer, http.StatusTooManyRequests, map[string]any{
				"message": "You have exceeded your API rate limit.", "scope": limit.scope,
				"limit": limit.size, "current": limit.used, "reset": limit.seconds(request.At),
			})

			return answer
		}
	}

	points := 1

	fault := f.fault(request)
	if fault == nil || fault.AfterEffect {
		if graphQL {
			points = f.execute(answer, operation)
		} else {
			f.rest.ServeHTTP(answer, r)
		}
	}

	if fault != nil {
		answer = httptest.NewRecorder()
		answer.Code = 0

		if fault.Status != 0 {
			refuse(answer, fault.Status, fault.Message)
		}
	}

	user.used += points
	organization.used += points
	user.write(answer.Header(), request.At)
	organization.write(answer.Header(), request.At)

	if graphQL {
		answer.Header().Set("RateLimit-Complexity-Actual", strconv.Itoa(points))
	}

	return answer
}

func (f *Fake) fault(request Request) *Fault {
	for i, fault := range f.faults {
		if !fault.matches(request) {
			continue
		}

		if fault.Times > 0 {
			fault.Times--
		}

		if fault.Times == 0 {
			f.faults = slices.Delete(f.faults, i, i+1)
		}

		return fault
	}

	return nil
}

// execute runs a GraphQL operation, and returns its cost. Buildkite answers 200 also for an error.
func (f *Fake) execute(w http.ResponseWriter, operation graphQLRequest) int {
	handler, ok := f.operations[operation.OperationName]
	if !ok {
		reply(w, http.StatusOK, graphQLErrors(nil, []string{"the fake has no operation " + operation.OperationName}))

		return 1
	}

	data, points, errors := handler(operation.Variables)
	reply(w, http.StatusOK, graphQLErrors(data, errors))

	return points
}

func graphQLErrors(data any, messages []string) map[string]any {
	body := map[string]any{"data": data}

	errors := make([]map[string]string, 0, len(messages))
	for _, message := range messages {
		errors = append(errors, map[string]string{"message": message})
	}

	if len(errors) > 0 {
		body["errors"] = errors
	}

	return body
}

// limit counts what one scope used in a fixed period.
type limit struct {
	scope, prefix string
	size, used    int
	period        time.Duration
	end           time.Time
}

func newLimits(limits Limits) map[string]*limit {
	const points = 5 * time.Minute

	return map[string]*limit{
		"rest_user": {
			scope: "rest_user", prefix: "RateLimit-User-", size: limits.UserRequests, period: time.Minute,
		},
		"rest": {
			scope: "rest", prefix: "RateLimit-", size: limits.OrganizationRequests, period: time.Minute,
		},
		"graphql_user": {
			scope: "graphql_user", prefix: "RateLimit-User-", size: limits.UserPoints, period: points,
		},
		"graphql": {
			scope: "graphql", prefix: "RateLimit-", size: limits.OrganizationPoints, period: points,
		},
	}
}

func (l *limit) advance(now time.Time) {
	if !now.Before(l.end) {
		l.used = 0
		l.end = now.Add(l.period)
	}
}

// seconds returns the time until the period ends, rounded up.
func (l *limit) seconds(now time.Time) int {
	return int((l.end.Sub(now) + time.Second - 1) / time.Second)
}

func (l *limit) write(header http.Header, now time.Time) {
	header.Set(l.prefix+"Limit", strconv.Itoa(l.size))
	header.Set(l.prefix+"Remaining", strconv.Itoa(max(0, l.size-l.used)))
	header.Set(l.prefix+"Reset", strconv.Itoa(l.seconds(now)))
}

// optional is a text field of a request, which can be missing, null, or a value.
type optional struct {
	present bool
	value   *string
}

// UnmarshalJSON runs only for a field that the request has.
func (o *optional) UnmarshalJSON(text []byte) error {
	o.present = true

	return json.Unmarshal(text, &o.value)
}

func (o optional) text() string {
	if o.value == nil {
		return ""
	}

	return *o.value
}

func reply(w http.ResponseWriter, status int, body any) {
	text, err := json.Marshal(body)
	if err != nil {
		panic(fmt.Sprintf("the fake cannot write its answer: %v", err))
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(text)
}

func refuse(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"message": message})
}

// replyPage writes one page of a REST list, with the Link header.
func replyPage[T any](w http.ResponseWriter, r *http.Request, objects []T) {
	query := r.URL.Query()
	number := positive(query, "page", 1)
	size := min(positive(query, "per_page", 30), 100)
	start := min((number-1)*size, len(objects))
	end := min(start+size, len(objects))

	if end < len(objects) {
		query.Set("page", strconv.Itoa(number+1))
		next := url.URL{Scheme: "http", Host: r.Host, Path: r.URL.Path, RawQuery: query.Encode()}
		w.Header().Set("Link", fmt.Sprintf(`<%s>; rel="next"`, next.String()))
	}

	reply(w, http.StatusOK, append([]T{}, objects[start:end]...))
}

func positive(query url.Values, name string, standard int) int {
	value, err := strconv.Atoi(query.Get(name))
	if err != nil || value < 1 {
		return standard
	}

	return value
}

// newIDs returns the two IDs of a new object: the UUID of REST, and the ID of GraphQL.
func newIDs(kind string) (id, graphQLID string) {
	id = uuid.Must(uuid.NewV7()).String()

	return id, base64.StdEncoding.EncodeToString([]byte(kind + "---" + id))
}
