// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// workers is the number of resources of one kind that the operator handles at the same time. A worker
// waits only for an answer of Buildkite, never for the rate limit.
const workers = 4

// SetupWithManager starts the reconciler with the manager. The targets are an empty value of each kind
// that the references of this kind can name.
func (r *Reconciler[R, O]) SetupWithManager(ctx context.Context, manager ctrl.Manager, targets ...Resource) error {
	scheme := manager.GetScheme()

	err := manager.GetFieldIndexer().IndexField(ctx, r.New(), referenceIndex,
		indexReferences(scheme, r.Full.References))
	if err != nil {
		return fmt.Errorf("index the references of the kind %s: %w", r.kind, err)
	}

	// A write to the status starts no pass, because the operator is its only writer.
	changed := predicate.Or[client.Object](predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{})

	blueprint := ctrl.NewControllerManagedBy(manager).
		For(r.New(), builder.WithPredicates(changed)).
		WithOptions(controller.Options{MaxConcurrentReconciles: workers})

	consent := false

	for _, target := range targets {
		if _, ok := target.(Shared); ok {
			consent = true
		}

		blueprint = blueprint.Watches(target, r.enqueueReferrers(scheme, target), builder.WithPredicates(targetChanged()))
	}

	// The labels of a namespace can decide the consent.
	if consent {
		blueprint = blueprint.Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(r.inNamespace),
			builder.WithPredicates(predicate.LabelChangedPredicate{}))
	}

	if err := blueprint.Complete(r); err != nil {
		return fmt.Errorf("add the controller of the kind %s: %w", r.kind, err)
	}

	return nil
}

// enqueueReferrers starts a pass for each resource that refers to a changed target.
func (r *Reconciler[R, O]) enqueueReferrers(scheme *runtime.Scheme, target Resource) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, object client.Object) []reconcile.Request {
		value, err := targetKey(scheme, target, client.ObjectKeyFromObject(object))
		if err != nil {
			log.FromContext(ctx).Error(err, "find the resources that refer to a target")

			return nil
		}

		return r.requests(ctx, client.MatchingFields{referenceIndex: value})
	})
}

func (r *Reconciler[R, O]) inNamespace(ctx context.Context, namespace client.Object) []reconcile.Request {
	return r.requests(ctx, client.InNamespace(namespace.GetName()))
}

func (r *Reconciler[R, O]) requests(ctx context.Context, option client.ListOption) []reconcile.Request {
	items, err := r.list(ctx, option)
	if err != nil {
		log.FromContext(ctx).Error(err, "find the resources that a change affects")

		return nil
	}

	requests := make([]reconcile.Request, 0, len(items))
	for _, item := range items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(item)})
	}

	return requests
}

// targetChanged ignores a change of a target that its referrers do not depend on, such as the time of its
// drift check.
func targetChanged() predicate.Predicate {
	return predicate.Funcs{UpdateFunc: func(change event.UpdateEvent) bool {
		before, ok := change.ObjectOld.(Resource)
		if !ok {
			return true
		}

		after, ok := change.ObjectNew.(Resource)
		if !ok {
			return true
		}

		return before.GetGeneration() != after.GetGeneration() ||
			before.Managed().ExternalID != after.Managed().ExternalID ||
			before.Managed().Ownership != after.Managed().Ownership
	}}
}
