// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package telemetry

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	"go.opentelemetry.io/otel/trace"
)

func TestProtocolOf(t *testing.T) {
	const endpoint = "http://collector:4318"

	for name, test := range map[string]struct {
		environment map[string]string
		want        string
		fails       bool
	}{
		"off without an endpoint": {},
		"HTTP by default":         {environment: map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": endpoint}, want: httpProtocol},
		"an endpoint of the signal": {
			environment: map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": endpoint}, want: httpProtocol,
		},
		"an endpoint of another signal": {
			environment: map[string]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": endpoint},
		},
		"a named exporter": {environment: map[string]string{"OTEL_TRACES_EXPORTER": "otlp"}, want: httpProtocol},
		"no exporter": {
			environment: map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": endpoint, "OTEL_TRACES_EXPORTER": "none"},
		},
		"disabled": {
			environment: map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": endpoint, "OTEL_SDK_DISABLED": "TRUE"},
		},
		"the protocol of the signal wins": {
			environment: map[string]string{
				"OTEL_TRACES_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc",
				"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
			},
			want: grpcProtocol,
		},
		"an unknown exporter": {environment: map[string]string{"OTEL_TRACES_EXPORTER": "zipkin"}, fails: true},
		"an unknown protocol": {
			environment: map[string]string{"OTEL_TRACES_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_PROTOCOL": "http/json"},
			fails:       true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := protocolOf("TRACES", func(name string) string { return test.environment[name] })
			if got != test.want || (err != nil) != test.fails {
				t.Errorf("got %q and the error %v, want %q and fails=%t", got, err, test.want, test.fails)
			}
		})
	}
}

func TestStartRefusesAnUnknownExporterForEachSignal(t *testing.T) {
	for _, signal := range []string{"TRACES", "METRICS", "LOGS"} {
		variable := "OTEL_" + signal + "_EXPORTER"

		_, err := Start(t.Context(), Options{Output: &bytes.Buffer{}, Getenv: func(name string) string {
			if name == variable {
				return "zipkin"
			}

			return ""
		}})
		if err == nil || !strings.Contains(err.Error(), variable) {
			t.Errorf("got the error %v, want one that names %s", err, variable)
		}
	}
}

func TestTheLogsGoToTheOutputWithoutAnExporter(t *testing.T) {
	var output bytes.Buffer

	telemetry, err := Start(t.Context(), Options{Output: &output, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}

	spanContext := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	ctx := trace.ContextWithSpanContext(t.Context(), spanContext)

	telemetry.Logger.WithName("test").WithValues("context", ctx).Info("hello", "kind", "Cluster")

	if err := telemetry.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	var line map[string]any
	if err := json.Unmarshal(output.Bytes(), &line); err != nil {
		t.Fatalf("%q is not one JSON line: %v", output.String(), err)
	}

	if line["msg"] != "hello" || line["kind"] != "Cluster" || line["trace_id"] != spanContext.TraceID().String() {
		t.Errorf("the line is %v", line)
	}

	if _, printed := line["context"]; printed {
		t.Error("the line has the context")
	}
}

func TestTeeSendsEachRecordToTheSinksThatWantIt(t *testing.T) {
	var quiet, verbose []string

	sink := func(lines *[]string, verbosity int) logr.LogSink {
		return funcr.New(func(prefix, arguments string) {
			*lines = append(*lines, prefix+" "+arguments)
		}, funcr.Options{Verbosity: verbosity}).GetSink()
	}

	logger := logr.New(tee{sink(&quiet, 0), sink(&verbose, 1)}).WithName("name").WithValues("a", 1)
	logger.V(1).Info("detail")
	logger.V(2).Info("nobody")
	logger.Error(errors.New("broken"), "failure")

	if len(quiet) != 1 || len(verbose) != 2 {
		t.Fatalf("got %q and %q", quiet, verbose)
	}

	for _, line := range append(quiet, verbose...) {
		if !strings.HasPrefix(line, "name ") || !strings.Contains(line, `"a"=1`) {
			t.Errorf("the line %q has no name or value", line)
		}
	}
}
