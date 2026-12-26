// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package controller holds the reconciler that every kind shares. It owns the finalizer, the
// conditions, the references, the adoption, the creates, and the deletions. A kind adds an Adapter,
// which maps its fields and calls Buildkite.
package controller

import (
	"context"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
)

// Resource is a custom resource of this project.
type Resource interface {
	client.Object
	// Management returns the shared part of the spec.
	Management() *v1alpha1.ManagementSpec
	// Managed returns the shared part of the status.
	Managed() *v1alpha1.ManagedStatus
	// OnDelete returns the deletion policy.
	OnDelete() v1alpha1.DeletionPolicy
}

// Shared is a cluster-scoped resource that a namespaced resource can refer to, if it consents.
type Shared interface {
	Resource
	// Consent returns the namespaces that can use the resource. Nil allows none.
	Consent() *v1alpha1.AllowedNamespaces
}

// Identity is what the shared reconciler has to know about an object in Buildkite.
type Identity struct {
	// ExternalID is the ID of the object.
	ExternalID string
	// GraphQLID is its ID in the GraphQL API, if it has one.
	GraphQLID string
	// CreatedAt is the time of the creation, by the clock of Buildkite.
	CreatedAt time.Time
}

// Reference is a field of a spec that names another object.
type Reference struct {
	// Field is the name of the field, such as "clusterRef".
	Field string
	// Target is an empty value of the kind that the field refers to.
	Target Resource
	// Namespace is empty for a cluster-scoped target.
	Namespace string
	// Name is the name of the target. It is empty when the spec gives a Buildkite ID instead.
	Name string
	// RawID is a Buildkite ID that a user wrote in place of a reference.
	RawID string
}

// Declared is a resource with the external ID of each object that it refers to.
type Declared[R Resource] struct {
	Resource R
	// Parents has the external ID for the name of each reference field.
	Parents map[string]string
}

// Adapter connects one kind to its objects in Buildkite. R is the custom resource, and O is the object
// as the API returns it. An adapter keeps no state and makes no decision: it returns each error as the
// client gave it, and the shared reconciler decides what the error means.
type Adapter[R Resource, O any] interface {
	// References returns the references of the spec. An optional reference that is not set is left out.
	References(resource R) []Reference
	// Key returns the text by which Find recognises the object of this resource.
	Key(resource R) string
	// Identify returns the identity of an object.
	Identify(object O) Identity
	// Compare returns the fields that the spec declares and that have another value in Buildkite. A
	// field that the spec leaves out is not a difference.
	Compare(declared Declared[R], object O) []v1alpha1.Difference
	// Record writes the fields of the status that only this kind has.
	Record(resource R, object O)

	// Get reads one object by its ID.
	Get(ctx context.Context, declared Declared[R], externalID string) (O, error)
	// Find returns every object with the key. It must read from Buildkite, not from a snapshot.
	Find(ctx context.Context, declared Declared[R], key string) ([]O, error)
	// Create sends one create request, and never repeats it.
	Create(ctx context.Context, declared Declared[R]) (O, error)
	// Update changes the fields that differ, and returns the object after the change.
	Update(ctx context.Context, declared Declared[R], object O, differences []v1alpha1.Difference) (O, error)
	// Delete deletes or archives the object.
	Delete(ctx context.Context, declared Declared[R], externalID string) error
}

// Snapshot is the result of the last batched read of a kind.
type Snapshot[O any] interface {
	// Lookup returns what the snapshot knows about the object. It returns false if the snapshot has
	// nothing that is newer than the time.
	Lookup(externalID string, since time.Time) (buildkite.Reading[O], bool)
}
