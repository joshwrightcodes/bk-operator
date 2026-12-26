// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package telemetry

import (
	"context"

	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel/trace"
)

// tee sends each record to several sinks.
type tee []logr.LogSink

func (t tee) Init(info logr.RuntimeInfo) {
	for _, sink := range t {
		sink.Init(info)
	}
}

func (t tee) Enabled(level int) bool {
	for _, sink := range t {
		if sink.Enabled(level) {
			return true
		}
	}

	return false
}

func (t tee) Info(level int, message string, values ...any) {
	for _, sink := range t {
		if sink.Enabled(level) {
			sink.Info(level, message, values...)
		}
	}
}

func (t tee) Error(err error, message string, values ...any) {
	for _, sink := range t {
		sink.Error(err, message, values...)
	}
}

func (t tee) WithValues(values ...any) logr.LogSink {
	return t.each(func(sink logr.LogSink) logr.LogSink { return sink.WithValues(values...) })
}

func (t tee) WithName(name string) logr.LogSink {
	return t.each(func(sink logr.LogSink) logr.LogSink { return sink.WithName(name) })
}

func (t tee) each(change func(logr.LogSink) logr.LogSink) tee {
	changed := make(tee, 0, len(t))
	for _, sink := range t {
		changed = append(changed, change(sink))
	}

	return changed
}

// traced replaces a value that is a context with the ID of its trace. The bridge of OpenTelemetry reads
// the trace from such a value on its own, but a text sink would print the context.
type traced struct{ logr.LogSink }

func (t traced) Info(level int, message string, values ...any) {
	t.LogSink.Info(level, message, withTrace(values)...)
}

func (t traced) Error(err error, message string, values ...any) {
	t.LogSink.Error(err, message, withTrace(values)...)
}

func (t traced) WithValues(values ...any) logr.LogSink {
	return traced{t.LogSink.WithValues(withTrace(values)...)}
}

func (t traced) WithName(name string) logr.LogSink { return traced{t.LogSink.WithName(name)} }

func withTrace(values []any) []any {
	result := make([]any, 0, len(values))

	for i := 0; i < len(values); i += 2 {
		if i+1 == len(values) {
			return append(result, values[i])
		}

		ctx, ok := values[i+1].(context.Context)
		if !ok {
			result = append(result, values[i], values[i+1])

			continue
		}

		if span := trace.SpanContextFromContext(ctx); span.HasTraceID() {
			result = append(result, "trace_id", span.TraceID().String())
		}
	}

	return result
}
