// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
)

// referenceIndex is the name of the cache index that finds the resources which refer to a resource.
const referenceIndex = "references"

// targetKey is the value of the index for one target.
func targetKey(scheme *runtime.Scheme, target Resource, key client.ObjectKey) (string, error) {
	kind, err := apiutil.GVKForObject(target, scheme)
	if err != nil {
		return "", err
	}

	return kind.GroupKind().String() + "/" + key.String(), nil
}

// indexReferences returns the function that fills the index.
func indexReferences[R Resource](scheme *runtime.Scheme, references func(R) []Reference) client.IndexerFunc {
	return func(object client.Object) []string {
		resource, ok := object.(R)
		if !ok {
			return nil
		}

		var keys []string

		for _, reference := range references(resource) {
			if reference.Name == "" {
				continue
			}

			key, err := targetKey(scheme, reference.Target, client.ObjectKey{Namespace: reference.Namespace, Name: reference.Name})
			if err == nil {
				keys = append(keys, key)
			}
		}

		return keys
	}
}

// resolved is the result of the lookup of the references. The external IDs are there also when the
// check failed, because a deletion needs them and does not depend on the consent.
type resolved struct {
	parents map[string]string
	// problem is the first reason why the resource cannot use a reference.
	problem error
	// missing is the first problem of a reference whose external ID is not known. No request to Buildkite
	// is possible without it.
	missing error
}

// resolve reads each reference of the resource, and checks that the resource can use it.
func (p *pass[R, O]) resolve(ctx context.Context) (resolved, error) {
	result := resolved{parents: map[string]string{}}

	for _, reference := range p.adapter.References(p.resource) {
		externalID, err := p.follow(ctx, reference)

		if _, stops := asStopped(err); err != nil && !stops {
			return resolved{}, err
		}

		if externalID != "" {
			result.parents[reference.Field] = externalID
		} else if result.missing == nil {
			result.missing = err
		}

		if result.problem == nil {
			result.problem = err
		}
	}

	return result, nil
}

// follow returns the external ID of the target, if it has one, and the reason why the resource cannot
// use it, if there is one.
func (p *pass[R, O]) follow(ctx context.Context, reference Reference) (string, error) {
	if reference.Name == "" && reference.RawID == "" {
		return "", fmt.Errorf("the reference %s names nothing", reference.Field)
	}

	if reference.Name == "" {
		if !p.settings.RawIDs.Allows(p.resource.GetNamespace()) {
			return reference.RawID, stop(localRetry, v1alpha1.ReasonReferenceNotAllowed,
				"The namespace cannot use a Buildkite ID in place of a reference, as %s does.", reference.Field)
		}

		return reference.RawID, nil
	}

	target, ok := reference.Target.DeepCopyObject().(Resource)
	if !ok {
		return "", fmt.Errorf("the target of %s is not a resource of this project", reference.Field)
	}

	key := client.ObjectKey{Namespace: reference.Namespace, Name: reference.Name}

	err := p.client.Get(ctx, key, target)
	if apierrors.IsNotFound(err) {
		return "", stop(localRetry, v1alpha1.ReasonReferenceNotReady, "%s names %q, which does not exist.",
			reference.Field, reference.Name)
	}

	if err != nil {
		return "", fmt.Errorf("read the target of %s: %w", reference.Field, err)
	}

	externalID := target.Managed().ExternalID
	namespace := p.resource.GetNamespace()

	// The consent comes first, so that a namespace without it learns nothing about the target.
	if shared, ok := target.(Shared); ok && namespace != "" {
		allowed, err := consents(ctx, p.client, shared, namespace)
		if err != nil {
			return "", err
		}

		if !allowed {
			return externalID, stop(localRetry, v1alpha1.ReasonReferenceNotAllowed,
				"%s names %q, which does not allow the namespace %q.", reference.Field, reference.Name, namespace)
		}
	}

	if externalID == "" || target.Managed().Ownership == "" {
		return "", stop(localRetry, v1alpha1.ReasonReferenceNotReady, "%s names %q, which has no Buildkite object yet.",
			reference.Field, reference.Name)
	}

	// The deletion of the target waits for the resources that have an object. A new one would extend it.
	if !target.GetDeletionTimestamp().IsZero() && p.resource.Managed().ExternalID == "" {
		return externalID, stop(localRetry, v1alpha1.ReasonReferenceNotReady, "%s names %q, which is being deleted.",
			reference.Field, reference.Name)
	}

	observed := target.Management().ManagementPolicy == v1alpha1.ManagementObserveOnly ||
		target.Managed().Ownership == v1alpha1.OwnershipObserved

	if namespace != "" && reference.Namespace == namespace && observed && !observeOnly(p.resource) {
		return externalID, stop(localRetry, v1alpha1.ReasonParentObserveOnly,
			"%s names %q, which is observe-only, so this resource has to be observe-only too.",
			reference.Field, reference.Name)
	}

	return externalID, nil
}

// consents says if the shared resource allows the namespace.
func consents(ctx context.Context, reader client.Reader, shared Shared, namespace string) (bool, error) {
	consent := shared.Consent()
	if consent == nil {
		return false, nil
	}

	switch consent.From {
	case v1alpha1.NamespacesAll:
		return true, nil
	case v1alpha1.NamespacesSelector:
	default:
		return false, nil
	}

	if consent.Selector == nil {
		return false, nil
	}

	selector, err := metav1.LabelSelectorAsSelector(consent.Selector)
	if err != nil {
		// A selector that means nothing allows nobody.
		return false, nil //nolint:nilerr // the person who wrote the selector sees that nobody is allowed
	}

	var record corev1.Namespace
	if err := reader.Get(ctx, client.ObjectKey{Name: namespace}, &record); err != nil {
		return false, fmt.Errorf("read the labels of the namespace: %w", err)
	}

	return selector.Matches(labels.Set(record.Labels)), nil
}

// dependent returns the name of a resource of this kind that keeps the target from its deletion.
func (r *Reconciler[R, O]) dependent(ctx context.Context, target Resource) (string, error) {
	value, err := targetKey(r.client.Scheme(), target, client.ObjectKeyFromObject(target))
	if err != nil {
		return "", err
	}

	items, err := r.list(ctx, client.MatchingFields{referenceIndex: value})
	if err != nil {
		return "", err
	}

	for _, item := range items {
		// Without this, a namespace that the platform team never allowed could block the target.
		if shared, ok := target.(Shared); ok && item.GetNamespace() != "" &&
			item.Managed().ExternalID == "" && item.Managed().PendingCreate == nil {
			allowed, err := consents(ctx, r.client, shared, item.GetNamespace())
			if err != nil {
				return "", err
			}

			if !allowed {
				continue
			}
		}

		return r.kind + " " + client.ObjectKeyFromObject(item).String(), nil
	}

	return "", nil
}

func observeOnly(resource Resource) bool {
	return resource.Management().ManagementPolicy == v1alpha1.ManagementObserveOnly
}
