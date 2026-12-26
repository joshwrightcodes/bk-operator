//go:build integration

// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package integration

import (
	"compress/gzip"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	collectorlogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortraces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

func apiextensionsScheme(t *testing.T) *runtime.Scheme {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := apiextensionsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	return scheme
}

// collector is an OpenTelemetry Collector that remembers what it gets.
type collector struct {
	mu      sync.Mutex
	metrics map[string]bool
	// spans has the names of the spans of each trace, and logs has the traces of the log records.
	spans map[string][]string
	logs  map[string]bool
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body io.Reader = r.Body

	if r.Header.Get("Content-Encoding") == "gzip" {
		unzipped, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		body = unzipped
	}

	data, err := io.ReadAll(body)
	if err == nil {
		err = c.receive(r.URL.Path, data)
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

func (c *collector) receive(path string, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch path {
	case "/v1/metrics":
		var request collectormetrics.ExportMetricsServiceRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return err
		}

		for _, resource := range request.ResourceMetrics {
			for _, scope := range resource.ScopeMetrics {
				for _, metric := range scope.Metrics {
					c.metrics[metric.Name] = true
				}
			}
		}
	case "/v1/traces":
		var request collectortraces.ExportTraceServiceRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return err
		}

		for _, resource := range request.ResourceSpans {
			for _, scope := range resource.ScopeSpans {
				for _, span := range scope.Spans {
					id := hex.EncodeToString(span.TraceId)
					c.spans[id] = append(c.spans[id], span.Name)
				}
			}
		}
	case "/v1/logs":
		var request collectorlogs.ExportLogsServiceRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return err
		}

		for _, resource := range request.ResourceLogs {
			for _, scope := range resource.ScopeLogs {
				for _, record := range scope.LogRecords {
					c.logs[hex.EncodeToString(record.TraceId)] = true
				}
			}
		}
	}

	return nil
}

func TestACollectorReceivesTheMetricsTheTracesAndTheLogs(t *testing.T) {
	received := &collector{metrics: map[string]bool{}, spans: map[string][]string{}, logs: map[string]bool{}}
	server := httptest.NewServer(received)
	t.Cleanup(server.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", server.URL)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "300")

	i := newInstall(t)
	run := i.start()

	// The lost answer makes the operator write a log record during the pass.
	i.buildkite.Inject(fakebuildkite.Fault{Method: http.MethodPost})
	i.create("observed", v1alpha1.ClusterSpec{Name: "Observed"})
	i.waitFor("observed", v1alpha1.ReasonCreateUncertain)
	eventually(t, "the metrics of the resources", func() bool {
		received.mu.Lock()
		defer received.mu.Unlock()

		return received.metrics["bk_operator.resources"]
	})
	run.stop()

	if answers(t, run.health, "/metrics") {
		t.Error("the operator serves /metrics")
	}

	received.mu.Lock()
	defer received.mu.Unlock()

	joined := false

	for trace := range received.logs {
		names := strings.Join(received.spans[trace], " ")
		joined = joined || strings.Contains(names, "reconcile Cluster") && strings.Contains(names, "buildkite.request")
	}

	if !joined {
		t.Errorf("no log record belongs to a trace of a pass: logs %v, spans %v", received.logs, received.spans)
	}

	if !strings.Contains(run.output.String(), `"trace_id"`) {
		t.Error("the text log has no trace")
	}

	if !received.metrics["controller_runtime_reconcile_total"] {
		t.Error("the metrics of controller-runtime are missing")
	}

	compareWithTheGuide(t, received.metrics)
}

// compareWithTheGuide checks that docs/telemetry.md lists each metric of the project, and no other.
func compareWithTheGuide(t *testing.T, received map[string]bool) {
	t.Helper()

	guide, err := os.ReadFile("../../docs/telemetry.md")
	if err != nil {
		t.Fatal(err)
	}

	listed := map[string]bool{}
	for _, match := range regexp.MustCompile("(?m)^\\| `((?:bk_operator|buildkite)\\.[a-z_.]+)`").FindAllSubmatch(guide, -1) {
		listed[string(match[1])] = true
	}

	for name := range received {
		if (strings.HasPrefix(name, "bk_operator.") || strings.HasPrefix(name, "buildkite.")) && !listed[name] {
			t.Errorf("docs/telemetry.md does not list %s", name)
		}
	}

	// No kind uses GraphQL yet, so this counter has no value.
	received["buildkite.client.points"] = true

	for name := range listed {
		if !received[name] {
			t.Errorf("docs/telemetry.md lists %s, which the operator does not send", name)
		}
	}
}
