// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package buildkite

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const instrumentation = "github.com/joshwrightcodes/bk-operator/internal/buildkite"

// telemetry records the calls through the global OpenTelemetry providers. They do nothing until the
// operator sets them.
type telemetry struct {
	tracer   trace.Tracer
	requests metric.Int64Counter
	points   metric.Int64Counter
}

func newTelemetry(budget *budget) (*telemetry, error) {
	meter := otel.Meter(instrumentation)

	requests, err := meter.Int64Counter("buildkite.client.requests",
		metric.WithUnit("{request}"),
		metric.WithDescription("Requests to Buildkite. The status is 0 without a response, and "+
			"\"held\" for a request that the rate budget did not send."))
	if err != nil {
		return nil, err
	}

	points, err := meter.Int64Counter("buildkite.client.points",
		metric.WithUnit("{point}"),
		metric.WithDescription("GraphQL complexity points that the requests used."))
	if err != nil {
		return nil, err
	}

	limit, err := meter.Int64ObservableGauge("buildkite.allowance.limit",
		metric.WithDescription("The requests or points that Buildkite allows in a period."))
	if err != nil {
		return nil, err
	}

	remaining, err := meter.Int64ObservableGauge("buildkite.allowance.remaining",
		metric.WithDescription("The requests or points that are left in the current period."))
	if err != nil {
		return nil, err
	}

	_, err = meter.RegisterCallback(func(_ context.Context, observer metric.Observer) error {
		for _, level := range budget.levels() {
			attributes := metric.WithAttributes(
				attribute.String("buildkite.api", string(level.api)),
				attribute.String("buildkite.scope", level.scope))
			observer.ObserveInt64(limit, int64(level.limit), attributes)
			observer.ObserveInt64(remaining, int64(level.remaining), attributes)
		}

		return nil
	}, limit, remaining)
	if err != nil {
		return nil, err
	}

	return &telemetry{tracer: otel.Tracer(instrumentation), requests: requests, points: points}, nil
}

func attributesOf(call call) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("buildkite.api", string(call.api)),
		attribute.String("buildkite.class", call.class.String()),
	}
}

func (t *telemetry) startWait(ctx context.Context, call call) (context.Context, trace.Span) {
	return t.tracer.Start(ctx, "buildkite.wait", trace.WithAttributes(attributesOf(call)...))
}

func (t *telemetry) startRequest(ctx context.Context, call call) (context.Context, trace.Span) {
	return t.tracer.Start(ctx, "buildkite.request",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(append(attributesOf(call), attribute.String("buildkite.operation", call.name))...))
}

// refused records a request that the budget did not send.
func (t *telemetry) refused(ctx context.Context, span trace.Span, call call, err error) {
	span.SetStatus(codes.Error, err.Error())
	t.requests.Add(ctx, 1, metric.WithAttributes(append(attributesOf(call), attribute.String("status", "held"))...))
}

// finished records a request that was sent. The status is 0 if no response came.
func (t *telemetry) finished(ctx context.Context, span trace.Span, call call, status, points int, err error) {
	span.SetAttributes(attribute.Int("http.response.status_code", status))

	if err != nil {
		span.SetStatus(codes.Error, err.Error())
	}

	attributes := attributesOf(call)
	t.requests.Add(ctx, 1, metric.WithAttributes(append(attributes, attribute.Int("status", status))...))

	if call.api == apiGraphQL {
		t.points.Add(ctx, int64(points), metric.WithAttributes(attributes...))
	}
}
