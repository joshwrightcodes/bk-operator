// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	library "github.com/buildkite/go-buildkite/v5"
	testingclock "k8s.io/utils/clock/testing"

	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

var start = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

func newClient(t *testing.T, options fakebuildkite.Options) (*buildkite.Client, *fakebuildkite.Server, *testingclock.FakeClock) {
	t.Helper()

	now := testingclock.NewFakeClock(start)
	options.Clock = now
	server := fakebuildkite.New(t, options)

	client, err := buildkite.New(buildkite.Options{
		Organization: server.Organization().Slug,
		TokenFile:    server.TokenFile,
		BaseURL:      server.URL,
		GraphQLURL:   server.GraphQLURL,
		Clock:        now,
	})
	if err != nil {
		t.Fatal(err)
	}

	return client, server, now
}

func change(t *testing.T) context.Context {
	t.Helper()

	return buildkite.WithClass(t.Context(), buildkite.ClassChange)
}

func query(ctx context.Context, client *buildkite.Client, name, text string) (map[string]any, error) {
	data := map[string]any{}
	err := client.GraphQL.MakeRequest(ctx, &graphql.Request{OpName: name, Query: text}, &graphql.Response{Data: &data})

	return data, err
}

func TestTheClientServesTheLifeOfACluster(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	ctx := change(t)
	organization := client.Organization()

	created, _, err := client.REST.Clusters.Create(ctx, organization,
		library.ClusterCreate{Name: "production", Description: "Main", Color: "#fff"})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := client.REST.Clusters.Update(ctx, organization, created.ID,
		library.ClusterUpdate{Color: library.Some("")}); err != nil {
		t.Fatal(err)
	}

	read, _, err := client.REST.Clusters.Get(ctx, organization, created.ID)
	if err != nil {
		t.Fatal(err)
	}

	if read.Name != "production" || read.Description != "Main" || read.Color != "" {
		t.Errorf("the cluster is %+v", read)
	}

	if _, err := client.REST.Clusters.Delete(ctx, organization, created.ID); err != nil {
		t.Fatal(err)
	}

	_, _, err = client.REST.Clusters.Get(ctx, organization, created.ID)
	if !buildkite.IsNotFound(err) {
		t.Errorf("the deleted cluster gives %v", err)
	}

	if writes := server.Writes(); len(writes) != 3 {
		t.Errorf("the fake recorded %d writes, not 3", len(writes))
	}
}

func TestCallReachesAnEndpointWithoutALibraryMethod(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})

	var organization struct{ ID string }
	if err := client.Call(change(t), http.MethodGet, "v2/organizations/example", nil, &organization); err != nil {
		t.Fatal(err)
	}

	if organization.ID != server.Organization().ID {
		t.Errorf("the ID is %q", organization.ID)
	}
}

func TestAReadOnlyClientSendsNoWrite(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	server.HandleGraphQL("Read", func(json.RawMessage) (any, int, []string) { return map[string]any{"ok": true}, 1, nil })

	cluster := server.AddCluster(fakebuildkite.Cluster{Name: "production"})
	limited := client.ReadOnly()
	ctx := change(t)

	_, _, create := limited.REST.Clusters.Create(ctx, "example", library.ClusterCreate{Name: "other"})
	_, _, update := limited.REST.Clusters.Update(ctx, "example", cluster.ID, library.ClusterUpdate{Name: library.Some("x")})
	_, remove := limited.REST.Clusters.Delete(ctx, "example", cluster.ID)
	_, mutation := query(ctx, limited, "Change", "\nmutation Change { ok }")
	raw := limited.Call(ctx, http.MethodPost, server.GraphQLURL, map[string]string{"query": "mutation { ok }"}, nil)
	nested := limited.ReadOnly().Call(ctx, http.MethodPost, "v2/organizations/example/clusters", nil, nil)

	for name, err := range map[string]error{
		"create": create, "update": update, "delete": remove, "mutation": mutation, "raw GraphQL": raw, "nested": nested,
	} {
		if !errors.Is(err, buildkite.ErrReadOnly) || buildkite.OutcomeOf(err) != buildkite.OutcomeNothing {
			t.Errorf("%s gives %v", name, err)
		}
	}

	if requests := server.Requests(); len(requests) != 0 {
		t.Errorf("the fake received %+v", requests)
	}

	if _, _, err := limited.REST.Clusters.Get(ctx, "example", cluster.ID); err != nil {
		t.Errorf("a REST read gives %v", err)
	}

	if _, err := query(ctx, limited, "Read", "\nquery Read { ok }"); err != nil {
		t.Errorf("a GraphQL read gives %v", err)
	}
}

func TestANewTokenNeedsNoRestart(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	get := func() error {
		_, _, err := client.REST.Organizations.Get(change(t), "example")

		return err
	}

	if err := get(); err != nil {
		t.Fatal(err)
	}

	server.SetTokens(fakebuildkite.DefaultToken, "second")

	if err := os.WriteFile(server.TokenFile, []byte("second\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	server.SetTokens("second")

	if err := get(); err != nil {
		t.Errorf("the new token gives %v", err)
	}

	if err := os.WriteFile(server.TokenFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := get(); err == nil || buildkite.OutcomeOf(err) != buildkite.OutcomeNothing {
		t.Errorf("an empty file gives %v", err)
	}

	if err := os.Remove(server.TokenFile); err != nil {
		t.Fatal(err)
	}

	if err := get(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file gives %v", err)
	}
}

func TestTheTokenGoesToBuildkiteOnly(t *testing.T) {
	client, _, _ := newClient(t, fakebuildkite.Options{})
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("another host received a request")
	}))

	defer other.Close()

	if err := client.Call(change(t), http.MethodGet, other.URL, nil, nil); err == nil {
		t.Error("the client accepted another host")
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	server.Inject(fakebuildkite.Fault{Status: http.StatusFound})

	err := client.Call(change(t), http.MethodGet, "v2/organizations/example", nil, nil)

	var refusal *buildkite.APIError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusFound {
		t.Errorf("a redirect gives %v", err)
	}
}

func TestTheOutcomeOfACreate(t *testing.T) {
	for name, test := range map[string]struct {
		fault   fakebuildkite.Fault
		want    buildkite.Outcome
		created int
	}{
		"refused":                       {fakebuildkite.Fault{Status: 422, Message: "Validation failed"}, buildkite.OutcomeNothing, 0},
		"no access":                     {fakebuildkite.Fault{Status: 403, Message: "Forbidden"}, buildkite.OutcomeNothing, 0},
		"rate limited":                  {fakebuildkite.Fault{Status: 429}, buildkite.OutcomeNothing, 0},
		"request timeout":               {fakebuildkite.Fault{Status: 408}, buildkite.OutcomeUnknown, 0},
		"server error before":           {fakebuildkite.Fault{Status: 500}, buildkite.OutcomeUnknown, 0},
		"server error after":            {fakebuildkite.Fault{Status: 502, AfterEffect: true}, buildkite.OutcomeUnknown, 1},
		"connection closed before":      {fakebuildkite.Fault{}, buildkite.OutcomeUnknown, 0},
		"connection closed after":       {fakebuildkite.Fault{AfterEffect: true}, buildkite.OutcomeUnknown, 1},
		"another operation is affected": {fakebuildkite.Fault{Method: http.MethodDelete}, buildkite.OutcomeDone, 1},
	} {
		t.Run(name, func(t *testing.T) {
			client, server, _ := newClient(t, fakebuildkite.Options{})
			server.Inject(test.fault)

			_, _, err := client.REST.Clusters.Create(change(t), "example", library.ClusterCreate{Name: "production"})
			if got := buildkite.OutcomeOf(err); got != test.want {
				t.Errorf("the outcome of %v is %d, not %d", err, got, test.want)
			}

			// One request, because a repeated create could make a second object.
			if writes := server.Writes(); len(writes) != 1 {
				t.Errorf("the client sent %d requests", len(writes))
			}

			if clusters := server.Clusters(); len(clusters) != test.created {
				t.Errorf("Buildkite has %d clusters, not %d", len(clusters), test.created)
			}
		})
	}
}

func TestACancelledRequestSentNothing(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	ctx, cancel := context.WithCancel(change(t))
	cancel()

	_, _, err := client.REST.Clusters.Create(ctx, "example", library.ClusterCreate{Name: "production"})
	if err == nil || len(server.Requests()) != 0 {
		t.Errorf("the error is %v, and the fake received %d requests", err, len(server.Requests()))
	}
}

func TestAGraphQLErrorKeepsTheData(t *testing.T) {
	client, server, _ := newClient(t, fakebuildkite.Options{})
	server.HandleGraphQL("Create", func(json.RawMessage) (any, int, []string) {
		return map[string]any{"id": "new"}, 3, []string{"a field failed", "hunter2 is wrong"}
	})

	ctx := buildkite.WithSecrets(change(t), "", "hunter", "hunter2")

	data, err := query(ctx, client, "Create", "mutation Create { id }")
	if data["id"] != "new" {
		t.Errorf("the data is %v", data)
	}

	var refusal *buildkite.GraphQLError
	if !errors.As(err, &refusal) || buildkite.OutcomeOf(err) != buildkite.OutcomeUnknown {
		t.Fatalf("the error is %v", err)
	}

	if want := "Buildkite refused Create: a field failed; [redacted] is wrong"; err.Error() != want {
		t.Errorf("the error is %q, not %q", err, want)
	}
}

func TestAnErrorHoldsNoSecret(t *testing.T) {
	const secret = "s3cret"

	client, server, _ := newClient(t, fakebuildkite.Options{})
	server.Inject(fakebuildkite.Fault{
		Status: 422, Message: secret + " and " + fakebuildkite.DefaultToken + " " + strings.Repeat("é", 2000),
	})

	_, _, err := client.REST.Clusters.Create(buildkite.WithSecrets(change(t), secret), "example",
		library.ClusterCreate{Name: "production"})
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), fakebuildkite.DefaultToken) {
		t.Errorf("the error is %v", err)
	}

	if len(err.Error()) > 1200 {
		t.Errorf("the error has %d bytes", len(err.Error()))
	}
}

func TestTheReasonOfARefusal(t *testing.T) {
	for body, want := range map[string]string{
		`{"message":"Validation failed","errors":[{"field":"name","code":"already_exists","value":"x"}]}`: "Buildkite answered 422: Validation failed; name already_exists",
		`{"message":"No","errors":["other form"]}`:                                                        "Buildkite answered 422: No",
		`{"errors":[{"message":"from GraphQL"}]}`:                                                         "Buildkite answered 422: from GraphQL",
		`<html>the page of a proxy with data</html>`:                                                      "Buildkite answered 422: Unprocessable Entity",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(body))
		}))

		file := t.TempDir() + "/token"
		if err := os.WriteFile(file, []byte("token"), 0o600); err != nil {
			t.Fatal(err)
		}

		client, err := buildkite.New(buildkite.Options{Organization: "example", TokenFile: file, BaseURL: server.URL})
		if err != nil {
			t.Fatal(err)
		}

		var refusal *buildkite.APIError
		if err := client.Call(change(t), http.MethodGet, "v2/x", nil, nil); !errors.As(err, &refusal) || refusal.Error() != want {
			t.Errorf("the body %s gives %v, not %q", body, err, want)
		}

		server.Close()
	}
}

func TestCaptureDateGivesTheTimeAtBuildkite(t *testing.T) {
	client, server, now := newClient(t, fakebuildkite.Options{})
	now.Step(1500 * time.Millisecond)

	ctx, date := buildkite.CaptureDate(change(t))
	if !date().IsZero() {
		t.Error("there is a date before the first response")
	}

	if _, _, err := client.REST.Clusters.List(ctx, "example", nil); err != nil {
		t.Fatal(err)
	}

	if want := start.Add(time.Second); !date().Equal(want) {
		t.Errorf("the date is %s, not %s", date(), want)
	}

	if cluster := server.AddCluster(fakebuildkite.Cluster{Name: "x"}); cluster.CreatedAt.Before(date()) {
		t.Error("a later object is older than the date")
	}
}

func TestNewRefusesWrongOptions(t *testing.T) {
	valid := buildkite.Options{Organization: "example", TokenFile: "token"}
	if _, err := buildkite.New(valid); err != nil {
		t.Fatal(err)
	}

	for name, edit := range map[string]func(*buildkite.Options){
		"no organization": func(o *buildkite.Options) { o.Organization = "" },
		"no token":        func(o *buildkite.Options) { o.TokenFile = "" },
		"share below 0":   func(o *buildkite.Options) { o.MaxDriftShare = -0.1 },
		"share above 1":   func(o *buildkite.Options) { o.MaxDriftShare = 1.1 },
		"no host":         func(o *buildkite.Options) { o.BaseURL = "api" },
		"wrong address":   func(o *buildkite.Options) { o.GraphQLURL = "http://a b" },
	} {
		options := valid
		edit(&options)

		if _, err := buildkite.New(options); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}
