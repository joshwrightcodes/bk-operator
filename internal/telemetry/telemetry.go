// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package telemetry sends the metrics, the traces, and the logs of the operator through OpenTelemetry
// (OTLP). The standard OTEL_* environment variables configure it. A signal is off until a variable
// names an endpoint or an exporter for it.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/go-logr/logr"
	"go.opentelemetry.io/contrib/bridges/otellogr"
	prometheusbridge "go.opentelemetry.io/contrib/bridges/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

const serviceName = "bk-operator"

// Options configures the telemetry.
type Options struct {
	// Version is the version of the operator.
	Version string
	// Output receives the logs as JSON lines, also when no exporter is on.
	Output io.Writer
	// Getenv reads an environment variable. The exporters read the environment of the process on their
	// own, so another function serves only a test of the choice of the exporters.
	Getenv func(string) string
}

// Telemetry is the running export.
type Telemetry struct {
	// Logger writes to the output, and to the exporter if there is one.
	Logger logr.Logger

	shutdown []func(context.Context) error
}

// Start sets the global providers of OpenTelemetry, and returns the logger.
func Start(ctx context.Context, options Options) (*Telemetry, error) {
	local := logr.FromSlogHandler(slog.NewJSONHandler(options.Output, nil))
	telemetry := &Telemetry{}

	description, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(
			attribute.String("service.name", serviceName),
			attribute.String("service.version", options.Version),
		),
		// The environment comes last, so that it wins.
		resource.WithFromEnv(),
	)
	if err != nil {
		return nil, fmt.Errorf("describe the operator for the telemetry: %w", err)
	}

	// A failure of the export goes only to the output, because its export would fail too.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { local.Error(err, "export the telemetry") }))

	if err := errors.Join(
		telemetry.startTraces(ctx, options.Getenv, description),
		telemetry.startMetrics(ctx, options.Getenv, description),
	); err != nil {
		return nil, errors.Join(err, telemetry.Stop(ctx))
	}

	logs, err := telemetry.startLogs(ctx, options.Getenv, description)
	if err != nil {
		return nil, errors.Join(err, telemetry.Stop(ctx))
	}

	sinks := []logr.LogSink{traced{local.GetSink()}}
	if logs != nil {
		sinks = append(sinks, otellogr.NewLogSink(serviceName, otellogr.WithLoggerProvider(logs)))
	}

	telemetry.Logger = logr.New(tee(sinks))

	return telemetry, nil
}

// Stop sends what is left, and ends the export.
func (t *Telemetry) Stop(ctx context.Context) error {
	var problems []error

	for _, stop := range t.shutdown {
		problems = append(problems, stop(ctx))
	}

	return errors.Join(problems...)
}

func (t *Telemetry) startTraces(ctx context.Context, getenv func(string) string, description *resource.Resource) error {
	protocol, err := protocolOf("TRACES", getenv)
	if err != nil || protocol == "" {
		return err
	}

	var exporter sdktrace.SpanExporter
	if protocol == grpcProtocol {
		exporter, err = otlptracegrpc.New(ctx)
	} else {
		exporter, err = otlptracehttp.New(ctx)
	}

	if err != nil {
		return fmt.Errorf("make the exporter of the traces: %w", err)
	}

	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(description))
	t.shutdown = append(t.shutdown, provider.Shutdown)

	otel.SetTracerProvider(provider)

	return nil
}

func (t *Telemetry) startMetrics(ctx context.Context, getenv func(string) string, description *resource.Resource) error {
	protocol, err := protocolOf("METRICS", getenv)
	if err != nil || protocol == "" {
		return err
	}

	var exporter sdkmetric.Exporter
	if protocol == grpcProtocol {
		exporter, err = otlpmetricgrpc.New(ctx)
	} else {
		exporter, err = otlpmetrichttp.New(ctx)
	}

	if err != nil {
		return fmt.Errorf("make the exporter of the metrics: %w", err)
	}

	// controller-runtime records its metrics in a Prometheus registry. The bridge reads them there.
	bridge := prometheusbridge.NewMetricProducer(prometheusbridge.WithGatherer(metrics.Registry))
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter, sdkmetric.WithProducer(bridge))),
		sdkmetric.WithResource(description),
	)
	t.shutdown = append(t.shutdown, provider.Shutdown)

	otel.SetMeterProvider(provider)

	return nil
}

// startLogs returns nil if the export of the logs is off.
func (t *Telemetry) startLogs(
	ctx context.Context, getenv func(string) string, description *resource.Resource,
) (*sdklog.LoggerProvider, error) {
	protocol, err := protocolOf("LOGS", getenv)
	if err != nil || protocol == "" {
		return nil, err
	}

	var exporter sdklog.Exporter
	if protocol == grpcProtocol {
		exporter, err = otlploggrpc.New(ctx)
	} else {
		exporter, err = otlploghttp.New(ctx)
	}

	if err != nil {
		return nil, fmt.Errorf("make the exporter of the logs: %w", err)
	}

	provider := sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)), sdklog.WithResource(description))
	t.shutdown = append(t.shutdown, provider.Shutdown)

	return provider, nil
}

const (
	grpcProtocol = "grpc"
	httpProtocol = "http/protobuf"
)

// protocolOf returns the protocol for a signal, or the empty text if its export is off. OpenTelemetry
// exports to localhost by default, and an install without a collector would then log an error each
// minute, so here an endpoint or an exporter has to be named.
func protocolOf(signal string, getenv func(string) string) (string, error) {
	if strings.EqualFold(getenv("OTEL_SDK_DISABLED"), "true") {
		return "", nil
	}

	exporter := "OTEL_" + signal + "_EXPORTER"

	switch value := getenv(exporter); value {
	case "none":
		return "", nil
	case "otlp":
	case "":
		if getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" && getenv("OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT") == "" {
			return "", nil
		}
	default:
		return "", fmt.Errorf("%s is %q, and the operator supports only otlp and none", exporter, value)
	}

	for _, name := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"} {
		switch value := getenv(name); value {
		case "":
		case grpcProtocol, httpProtocol:
			return value, nil
		default:
			return "", fmt.Errorf("%s is %q, and the operator supports only %s and %s", name, value, grpcProtocol, httpProtocol)
		}
	}

	return httpProtocol, nil
}
