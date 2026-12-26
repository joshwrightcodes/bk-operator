// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package fakebuildkite

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	testingclock "k8s.io/utils/clock/testing"
)

const clusters = "v2/organizations/example/clusters"

type answer struct {
	status int
	header http.Header
	body   map[string]any
}

func send(t *testing.T, server *Server, method, path, body string) answer {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Authorization", "Bearer "+DefaultToken)

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = response.Body.Close() }()

	text, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	fields := map[string]any{}
	_ = json.Unmarshal(text, &fields) // a list and an empty body stay out

	return answer{status: response.StatusCode, header: response.Header, body: fields}
}

func TestTheFakeAppliesTheLimits(t *testing.T) {
	now := testingclock.NewFakePassiveClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))
	server := New(t, Options{Clock: now, Limits: Limits{
		UserRequests: 2, OrganizationRequests: 10, UserPoints: 100, OrganizationPoints: 1000,
	}})
	server.HandleGraphQL("Read", func(json.RawMessage) (any, int, []string) { return nil, 60, nil })

	for range 2 {
		if response := send(t, server, http.MethodGet, clusters, ""); response.status != http.StatusOK {
			t.Fatalf("the status is %d", response.status)
		}
	}

	now.SetTime(now.Now().Add(10 * time.Second))

	response := send(t, server, http.MethodPost, clusters, `{"name":"x"}`)
	if response.status != http.StatusTooManyRequests || response.body["scope"] != "rest_user" || response.body["reset"] != 50.0 ||
		response.header.Get("RateLimit-User-Reset") != "50" || response.header.Get("RateLimit-User-Remaining") != "0" ||
		response.header.Get("RateLimit-Remaining") != "8" {
		t.Errorf("the refusal is %d %v %v", response.status, response.body, response.header)
	}

	if len(server.Clusters()) != 0 {
		t.Error("a refused request had an effect")
	}

	// GraphQL has its own limit, and the query that passes it still gets its answer.
	const query = `{"query":"query Read { x }","operationName":"Read"}`
	for _, want := range []int{200, 200, 429} {
		response := send(t, server, http.MethodPost, "graphql", query)
		if response.status != want {
			t.Errorf("the query gives %d, not %d", response.status, want)
		}
	}

	now.SetTime(now.Now().Add(50 * time.Second))

	if response := send(t, server, http.MethodGet, clusters, ""); response.status != http.StatusOK {
		t.Errorf("the next period gives %d", response.status)
	}
}

func TestTheFakeServesPages(t *testing.T) {
	server := New(t, Options{})
	for range 5 {
		server.AddCluster(Cluster{Name: "x"})
	}

	for path, next := range map[string]string{
		clusters:                        "",
		clusters + "?per_page=2":        "page=2&per_page=2",
		clusters + "?per_page=2&page=3": "",
		clusters + "?per_page=2&page=9": "",
	} {
		response := send(t, server, http.MethodGet, path, "")
		if link := response.header.Get("Link"); (next == "") != (link == "") || !strings.Contains(link, next) {
			t.Errorf("%s has the link %q", path, link)
		}
	}
}

func TestTheFakeChecksAndClearsFields(t *testing.T) {
	server := New(t, Options{})

	for _, body := range []string{`{}`, `{"name":" "}`, `{"name":null}`} {
		if response := send(t, server, http.MethodPost, clusters, body); response.status != http.StatusUnprocessableEntity {
			t.Errorf("a create with %s gives %d", body, response.status)
		}
	}

	if response := send(t, server, http.MethodPost, clusters, `{`); response.status != http.StatusBadRequest {
		t.Errorf("a wrong body gives %d", response.status)
	}

	created := send(t, server, http.MethodPost, clusters, `{"name":"x","description":"d","emoji":":x:","color":"#fff"}`)
	id, _ := created.body["id"].(string)

	if response := send(t, server, http.MethodPatch, clusters+"/"+id, `{"name":""}`); response.status != http.StatusUnprocessableEntity {
		t.Errorf("an update without a name gives %d", response.status)
	}

	if response := send(t, server, http.MethodPatch, clusters+"/"+id, `{`); response.status != http.StatusBadRequest {
		t.Errorf("a wrong body gives %d", response.status)
	}

	updated := send(t, server, http.MethodPatch, clusters+"/"+id, `{"description":null,"emoji":" ","default_queue_id":"q"}`)
	if updated.body["description"] != nil || updated.body["emoji"] != nil || updated.body["color"] != "#fff" ||
		updated.body["name"] != "x" || updated.body["default_queue_id"] != "q" {
		t.Errorf("the cluster is %v", updated.body)
	}
}

func TestATestChangesTheFakeByHand(t *testing.T) {
	server := New(t, Options{})
	cluster := server.AddCluster(Cluster{Name: "x"})

	if !server.EditCluster(cluster.ID, func(cluster *Cluster) { cluster.Name = "y" }) || server.Clusters()[0].Name != "y" {
		t.Error("the edit had no effect")
	}

	server.RemoveCluster(cluster.ID)

	if server.EditCluster(cluster.ID, func(*Cluster) {}) || len(server.Writes()) != 0 {
		t.Error("the cluster is still there, or the change counts as a write of the operator")
	}

	server.RenameOrganization("renamed")

	if response := send(t, server, http.MethodGet, clusters, ""); response.status != http.StatusNotFound {
		t.Errorf("the old slug gives %d", response.status)
	}

	if response := send(t, server, http.MethodGet, "v2/organizations/renamed", ""); response.body["id"] != server.Organization().ID {
		t.Errorf("the new slug gives %d %v", response.status, response.body)
	}
}

func TestAFaultAppliesToItsRequests(t *testing.T) {
	server := New(t, Options{})
	server.Inject(Fault{Path: "/v2/organizations/example/clusters/*", Status: 404, Times: -1})

	if response := send(t, server, http.MethodGet, clusters, ""); response.status != http.StatusOK {
		t.Errorf("another path gives %d", response.status)
	}

	cluster := server.AddCluster(Cluster{Name: "x"})

	for range 3 {
		if response := send(t, server, http.MethodGet, clusters+"/"+cluster.ID, ""); response.status != http.StatusNotFound {
			t.Errorf("the fault gives %d", response.status)
		}
	}

	server.ClearFaults()

	if response := send(t, server, http.MethodGet, clusters+"/"+cluster.ID, ""); response.status != http.StatusOK {
		t.Errorf("without the fault, the status is %d", response.status)
	}

	requests := server.Requests()
	if last := requests[len(requests)-2]; last.Status != 404 || last.Write || last.Token != DefaultToken {
		t.Errorf("the record is %+v", last)
	}
}

func TestAnUnknownOperationIsAnError(t *testing.T) {
	server := New(t, Options{})

	response := send(t, server, http.MethodPost, "graphql", `{"query":"mutation X { x }","operationName":"X"}`)
	if response.status != http.StatusOK || response.body["errors"] == nil || len(server.Writes()) != 1 {
		t.Errorf("the answer is %d %v", response.status, response.body)
	}
}
