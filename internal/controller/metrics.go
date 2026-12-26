// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"k8s.io/apimachinery/pkg/api/meta"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
)

// The names of the metrics. docs/telemetry.md describes them.
const (
	metricResources = "bk_operator.resources"
	metricHeld      = "bk_operator.deletions.held"
	metricDriftAge  = "bk_operator.drift_check.age"
)

// count is what the metrics say about the resources of one kind.
type count struct {
	kind    string
	reasons map[string]int64
	// age is the age of the oldest drift check, in seconds.
	age float64
}

func (r *Reconciler[R, O]) count(ctx context.Context) (count, error) {
	items, err := r.list(ctx)
	if err != nil {
		return count{}, err
	}

	result := count{kind: r.kind, reasons: map[string]int64{}}

	for _, item := range items {
		reason := "Pending"
		if synced := meta.FindStatusCondition(item.Managed().Conditions, v1alpha1.ConditionSynced); synced != nil {
			reason = synced.Reason
		}

		result.reasons[reason]++

		if last := item.Managed().LastDriftCheck; last != nil {
			result.age = max(result.age, r.Clock.Now().Sub(last.Time).Seconds())
		}
	}

	return result, nil
}

// ReportMetrics gives the metrics that describe the resources of every kind, until the context ends. The
// numbers come from the cache at the time of each export. The manager runs it only while this process
// holds the Lease, so two replicas do not report the same resources.
func (s *Shell) ReportMetrics(ctx context.Context) error {
	meter := otel.Meter(scope)

	resources, err := meter.Int64ObservableGauge(metricResources, metric.WithUnit("{resource}"),
		metric.WithDescription("Resources, by the reason of their Synced condition."))
	held, err2 := meter.Int64ObservableGauge(metricHeld, metric.WithUnit("{resource}"),
		metric.WithDescription("Deleted resources that wait because the hourly limit is used up."))
	age, err3 := meter.Float64ObservableGauge(metricDriftAge, metric.WithUnit("s"),
		metric.WithDescription("Age of the oldest drift check."))

	if err := errors.Join(err, err2, err3); err != nil {
		return fmt.Errorf("make the metrics: %w", err)
	}

	registration, err := meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		for _, kind := range s.kinds {
			result, err := kind.count(ctx)
			if err != nil {
				return err
			}

			name := attribute.String("k8s.resource.kind", result.kind)

			for reason, number := range result.reasons {
				observer.ObserveInt64(resources, number, metric.WithAttributes(name, attribute.String("reason", reason)))
			}

			observer.ObserveInt64(held, result.reasons[v1alpha1.ReasonDeletionHeld], metric.WithAttributes(name))
			observer.ObserveFloat64(age, result.age, metric.WithAttributes(name))
		}

		return nil
	}, resources, held, age)
	if err != nil {
		return fmt.Errorf("register the metrics: %w", err)
	}

	// The cache ends after this, and an export at the end of the process must not read it.
	<-ctx.Done()

	return registration.Unregister()
}
