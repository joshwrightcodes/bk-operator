// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package kinds has the adapter of each kind, one file for each, and adds the kinds to the manager.
package kinds

import (
	"context"
	"fmt"
	"time"

	api "github.com/buildkite/go-buildkite/v5"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/controller"
)

// Options are what the kinds need from the operator.
type Options struct {
	Shell     *controller.Shell
	Buildkite *buildkite.Client
	// DriftInterval is the time between two batched reads.
	DriftInterval time.Duration
}

// Add starts the controller of each kind with the manager.
func Add(ctx context.Context, mgr ctrl.Manager, options Options) error {
	return add(ctx, mgr, options, newCluster, newClusterList,
		func(client *buildkite.Client) clusters { return clusters{client} }, clusters.pages)
}

// add starts the controller of one kind. The targets are the kinds that its references can name.
func add[R controller.Resource, O any, A controller.Adapter[R, O]](
	ctx context.Context, mgr ctrl.Manager, options Options, empty func() R, list func() client.ObjectList,
	adapter func(*buildkite.Client) A, pages func(A) buildkite.PageFunc[O], targets ...controller.Resource,
) error {
	full := adapter(options.Buildkite)

	snapshot, err := buildkite.NewSnapshot(
		buildkite.SnapshotOptions{Interval: options.DriftInterval, Logger: mgr.GetLogger().WithName("snapshot")},
		func(object O) string { return full.Identify(object).ExternalID },
		pages(full),
	)
	if err != nil {
		return err
	}

	// The manager runs it only while this process holds the Lease.
	if err := mgr.Add(manager.RunnableFunc(snapshot.Run)); err != nil {
		return fmt.Errorf("add the batched read: %w", err)
	}

	reconciler, err := controller.New(options.Shell, controller.Kind[R, O]{
		New: empty, NewList: list, Snapshot: snapshot,
		Full: full, ReadOnly: adapter(options.Buildkite.ReadOnly()),
	})
	if err != nil {
		return err
	}

	return reconciler.SetupWithManager(ctx, mgr, targets...)
}

// differences collects the fields that differ.
type differences []v1alpha1.Difference

// text compares a text field. A nil value is not declared, so it never differs.
func (d *differences) text(field string, declared *string, actual string) {
	if declared != nil && *declared != actual {
		*d = append(*d, v1alpha1.Difference{Field: field, Declared: *declared, Actual: actual})
	}
}

// text returns a text field, or the empty text if it is not declared.
func text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func identity(id, graphQLID string, created *api.Timestamp) controller.Identity {
	result := controller.Identity{ExternalID: id, GraphQLID: graphQLID}
	if created != nil {
		result.CreatedAt = created.Time
	}

	return result
}

// find reads every page, and returns the objects that match.
func find[O any](ctx context.Context, pages buildkite.PageFunc[O], match func(O) bool) ([]O, error) {
	var found []O

	for cursor := ""; ; {
		page, err := pages(ctx, cursor)
		if err != nil {
			return nil, err
		}

		for _, object := range page.Objects {
			if match(object) {
				found = append(found, object)
			}
		}

		if page.Next == "" {
			return found, nil
		}

		// A search that ends early could miss an object, and the operator would create it again.
		if page.Next == cursor {
			return nil, fmt.Errorf("the page after %q is the same page", cursor)
		}

		cursor = page.Next
	}
}
