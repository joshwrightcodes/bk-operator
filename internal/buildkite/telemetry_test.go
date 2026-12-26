// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

func TestTheClientRecordsItsCalls(t *testing.T) {
	reader := metric.NewManualReader()
	spans := tracetest.NewSpanRecorder()

	meters, tracers := otel.GetMeterProvider(), otel.GetTracerProvider()

	otel.SetMeterProvider(metric.NewMeterProvider(metric.WithReader(reader)))
	otel.SetTracerProvider(trace.NewTracerProvider(trace.WithSpanProcessor(spans)))
	t.Cleanup(func() {
		otel.SetMeterProvider(meters)
		otel.SetTracerProvider(tracers)
	})

	client, server, _ := newClient(t, fakebuildkite.Options{})
	server.HandleGraphQL("Read", func(json.RawMessage) (any, int, []string) { return nil, 7, nil })
	server.Inject(fakebuildkite.Fault{Method: "GET", Status: 404, Message: "No"})

	_, _, _ = client.REST.Organizations.Get(change(t), "example")

	if _, err := query(change(t), client, "Read", "query Read { x }"); err != nil {
		t.Fatal(err)
	}

	// At 7 points each, 357 of these fit in the share of the drift checks, and the budget holds the rest.
	for range 401 {
		_, _ = query(t.Context(), client, "Read", "query Read { x }")
	}

	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}

	got := points(data)
	for name, want := range map[string]int64{
		"buildkite.client.requests{buildkite.api=rest,buildkite.class=change,status=404}":    1,
		"buildkite.client.requests{buildkite.api=graphql,buildkite.class=change,status=200}": 1,
		"buildkite.client.requests{buildkite.api=graphql,buildkite.class=drift,status=200}":  357,
		"buildkite.client.requests{buildkite.api=graphql,buildkite.class=drift,status=held}": 44,
		"buildkite.client.points{buildkite.api=graphql,buildkite.class=drift}":               357 * 7,
		"buildkite.allowance.limit{buildkite.api=graphql,buildkite.scope=organization}":      20_000,
		"buildkite.allowance.remaining{buildkite.api=graphql,buildkite.scope=user}":          5_000 - 358*7,
		"buildkite.allowance.remaining{buildkite.api=rest,buildkite.scope=user}":             49,
	} {
		if got[name] != want {
			t.Errorf("%s is %d, not %d", name, got[name], want)
		}
	}

	if t.Failed() {
		t.Log(slices.Sorted(maps.Keys(got)))
	}

	names := map[string]int{}
	for _, span := range spans.Ended() {
		names[span.Name()]++
	}

	if names["buildkite.wait"] != 403 || names["buildkite.request"] != 359 {
		t.Errorf("the spans are %v", names)
	}
}

// points returns each data point under its name and its attributes.
func points(data metricdata.ResourceMetrics) map[string]int64 {
	found := map[string]int64{}
	add := func(name string, points []metricdata.DataPoint[int64]) {
		for _, point := range points {
			found[fmt.Sprintf("%s{%s}", name, point.Attributes.Encoded(attribute.DefaultEncoder()))] = point.Value
		}
	}

	for _, scope := range data.ScopeMetrics {
		for _, one := range scope.Metrics {
			switch points := one.Data.(type) {
			case metricdata.Sum[int64]:
				add(one.Name, points.DataPoints)
			case metricdata.Gauge[int64]:
				add(one.Name, points.DataPoints)
			}
		}
	}

	return found
}
