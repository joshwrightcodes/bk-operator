// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
)

const (
	// blockedRetry is the wait of a deletion for the resources that refer to it.
	blockedRetry = 15 * time.Second
	// definitionAge is how long the operator trusts that the definition of a kind exists.
	definitionAge = 5 * time.Second
)

// errGone ends a pass whose resource has no finalizer any more.
var errGone = errors.New("the resource is gone")

// delete handles the object of a deleted resource, and then lets Kubernetes remove the resource.
func (p *pass[R, O]) delete(ctx context.Context) error {
	if !controllerutil.ContainsFinalizer(p.resource, v1alpha1.Finalizer) {
		return errGone
	}

	p.settled = false

	keep, err := p.keepsObject(ctx, definitionAge)
	if err != nil {
		return err
	}

	if keep {
		return p.letGo(ctx)
	}

	// The consent does not matter here, because the operator only removes what this resource made.
	references, err := p.resolve(ctx)
	if err != nil {
		return err
	}

	p.parents = references.parents

	if p.resource.Managed().PendingCreate != nil {
		if err := p.recover(ctx, references.missing); err != nil {
			return err
		}
	}

	externalID := p.resource.Managed().ExternalID
	if externalID == "" {
		return p.letGo(ctx)
	}

	if references.missing != nil {
		return references.missing
	}

	if !p.claims.hold(p.owner, idClaim(externalID)) {
		return p.conflict()
	}

	for _, other := range p.kinds {
		name, err := other.dependent(ctx, p.resource)
		if err != nil {
			return err
		}

		if name != "" {
			return stop(blockedRetry, v1alpha1.ReasonDeletionBlocked, "%s still refers to this resource.", name)
		}
	}

	return p.remove(ctx, externalID)
}

// remove deletes the object, if the limit of the hour allows it.
func (p *pass[R, O]) remove(ctx context.Context, externalID string) error {
	limit := p.settings.Deletion.MaxPerHour
	reservation := p.kind + "/" + externalID

	allowed, err := p.Deletions.Reserve(ctx, reservation, limit)
	if err != nil {
		return err
	}

	if !allowed {
		return stop(localRetry, v1alpha1.ReasonDeletionHeld,
			"The install deletes at most %d objects in an hour. Set deletionPolicy to Orphan to keep the object.", limit)
	}

	// Kubernetes can have started to delete the definition a moment ago.
	keep, err := p.keepsObject(ctx, 0)
	if err != nil {
		return err
	}

	if keep {
		return p.letGo(ctx)
	}

	err = p.adapter.Delete(buildkite.WithClass(ctx, buildkite.ClassChange), p.declared(), externalID)

	switch {
	case err == nil:
		p.event(corev1.EventTypeNormal, "Deleted", "Delete", "Deleted or archived the Buildkite object %s.", externalID)
	case buildkite.IsNotFound(err):
		log.FromContext(ctx).Info("the object was not in Buildkite any more")
	case buildkite.OutcomeOf(err) == buildkite.OutcomeNothing:
		if err := p.Deletions.Release(ctx, reservation); err != nil {
			return err
		}

		return remote(err)
	default:
		return remote(err)
	}

	return p.letGo(ctx)
}

// keepsObject says if the object stays in Buildkite. The ownership comes from the status, because a user
// who can only observe an object can still change the policy to Full and delete the resource at once.
func (p *pass[R, O]) keepsObject(ctx context.Context, age time.Duration) (bool, error) {
	if p.resource.Managed().Ownership == v1alpha1.OwnershipObserved || observeOnly(p.resource) ||
		p.resource.OnDelete() == v1alpha1.DeletionOrphan || p.settings.Deletion.OrphanAll {
		return true, nil
	}

	return p.definitionGoes(ctx, age)
}

// letGo removes the finalizer.
func (p *pass[R, O]) letGo(ctx context.Context) error {
	controllerutil.RemoveFinalizer(p.resource, v1alpha1.Finalizer)

	if err := p.patchMetadata(ctx); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("remove the finalizer: %w", err)
	}

	p.claims.release(p.owner)
	p.writes.Delete(p.resource.Managed().ExternalID)

	return errGone
}

// definitionGoes says if Kubernetes is deleting the definition of the kind. Kubernetes then deletes each
// resource of the kind, and nobody decided to delete their objects. It trusts an earlier answer up to
// the age.
func (r *Reconciler[R, O]) definitionGoes(ctx context.Context, age time.Duration) (bool, error) {
	r.definitionLock.Lock()
	defer r.definitionLock.Unlock()

	now := r.Clock.Now()
	if now.Sub(r.definitionRead) < age {
		return false, nil
	}

	name, err := r.definitionName()
	if err != nil {
		return false, err
	}

	var definition metav1.PartialObjectMetadata

	definition.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition",
	})

	err = r.Uncached.Get(ctx, client.ObjectKey{Name: name}, &definition)
	if apierrors.IsNotFound(err) {
		return true, nil
	}

	if err != nil {
		return false, fmt.Errorf("read the definition %s: %w", name, err)
	}

	if !definition.DeletionTimestamp.IsZero() {
		return true, nil
	}

	r.definitionRead = now

	return false, nil
}

func (r *Reconciler[R, O]) definitionName() (string, error) {
	kind, err := apiutil.GVKForObject(r.New(), r.client.Scheme())
	if err != nil {
		return "", err
	}

	mapping, err := r.client.RESTMapper().RESTMapping(kind.GroupKind(), kind.Version)
	if err != nil {
		return "", fmt.Errorf("find the definition of the kind %s: %w", r.kind, err)
	}

	return mapping.Resource.GroupResource().String(), nil
}
