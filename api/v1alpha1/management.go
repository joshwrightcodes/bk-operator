// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// Finalizer keeps a resource until the operator has handled its Buildkite object.
	Finalizer = "buildkite.wright.codes/finalizer"
	// RetryCreateAnnotation clears a create with an unknown result. Its value is the attempt ID that
	// the status names.
	RetryCreateAnnotation = "buildkite.wright.codes/retry-create"
)

// ManagementPolicy says what the operator may do with the Buildkite object.
//
// +kubebuilder:validation:Enum=Full;ObserveOnly
type ManagementPolicy string

const (
	// ManagementFull lets the operator create, update, and delete the object.
	ManagementFull ManagementPolicy = "Full"
	// ManagementObserveOnly lets the operator only read the object, and report the differences.
	ManagementObserveOnly ManagementPolicy = "ObserveOnly"
)

// DeletionPolicy says what happens to the Buildkite object when the resource is deleted. Each kind
// allows Orphan and one of the other two.
type DeletionPolicy string

const (
	// DeletionDelete deletes the object.
	DeletionDelete DeletionPolicy = "Delete"
	// DeletionArchive archives the object.
	DeletionArchive DeletionPolicy = "Archive"
	// DeletionOrphan leaves the object in Buildkite.
	DeletionOrphan DeletionPolicy = "Orphan"
)

// Ownership says how a resource got its Buildkite object.
//
// +kubebuilder:validation:Enum=Created;Adopted;Observed
type Ownership string

const (
	// OwnershipCreated means that the operator created the object for this resource.
	OwnershipCreated Ownership = "Created"
	// OwnershipAdopted means that the resource took over an object that existed.
	OwnershipAdopted Ownership = "Adopted"
	// OwnershipObserved means that the resource only reads the object, and does not own it.
	OwnershipObserved Ownership = "Observed"
)

// The types of the conditions of every kind.
const (
	// ConditionReady says that the object exists and can be used.
	ConditionReady = "Ready"
	// ConditionSynced says that the object matches the spec.
	ConditionSynced = "Synced"
)

// The reasons of the conditions.
const (
	// ReasonAvailable is the reason of Ready when the object exists.
	ReasonAvailable = "Available"
	// ReasonInSync is the reason of Synced when the object matches the spec.
	ReasonInSync = "InSync"
	// ReasonReferenceNotReady means that a referenced resource does not exist, or has no external ID.
	ReasonReferenceNotReady = "ReferenceNotReady"
	// ReasonReferenceNotAllowed means that the shared object does not allow this namespace.
	ReasonReferenceNotAllowed = "ReferenceNotAllowed"
	// ReasonParentObserveOnly means that the parent is observe-only, and this resource is not.
	ReasonParentObserveOnly = "ParentObserveOnly"
	// ReasonAlreadyExists means that Buildkite has an object with this key, and the resource does not
	// name its ID.
	ReasonAlreadyExists = "AlreadyExists"
	// ReasonObserveNotAllowed means that the namespace cannot observe existing objects.
	ReasonObserveNotAllowed = "ObserveNotAllowed"
	// ReasonAdoptionNotAllowed means that the namespace cannot adopt this object.
	ReasonAdoptionNotAllowed = "AdoptionNotAllowed"
	// ReasonOwnershipConflict means that another resource manages the same object.
	ReasonOwnershipConflict = "OwnershipConflict"
	// ReasonCreateUncertain means that the operator cannot tell if a create succeeded.
	ReasonCreateUncertain = "CreateUncertain"
	// ReasonExternalObjectMissing means that the object is not in Buildkite any more.
	ReasonExternalObjectMissing = "ExternalObjectMissing"
	// ReasonDriftDetected means that an observe-only resource differs from Buildkite.
	ReasonDriftDetected = "DriftDetected"
	// ReasonDeletionBlocked means that other resources still refer to this one.
	ReasonDeletionBlocked = "DeletionBlocked"
	// ReasonDeletionHeld means that the hourly limit for deletions is used up.
	ReasonDeletionHeld = "DeletionHeld"
	// ReasonRateLimited means that the API allowance is used up.
	ReasonRateLimited = "RateLimited"
	// ReasonRequestRefused means that Buildkite refused the request.
	ReasonRequestRefused = "RequestRefused"
	// ReasonRequestFailed means that Buildkite did not answer, or answered with an error of its own.
	ReasonRequestFailed = "RequestFailed"
)

// ManagementSpec holds the fields that every kind has in its spec.
type ManagementSpec struct {
	// ManagementPolicy is Full to manage the object, or ObserveOnly to compare it with the spec
	// without a write to Buildkite.
	//
	// +kubebuilder:default=Full
	// +optional
	ManagementPolicy ManagementPolicy `json:"managementPolicy,omitempty"`
	// ExternalID is the ID of a Buildkite object that exists. With the policy Full, the resource takes
	// the object over. It cannot change after it is set.
	//
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	// +optional
	ExternalID string `json:"externalID,omitempty"`
}

// PendingCreate records a create whose result the operator has not saved yet.
type PendingCreate struct {
	// AttemptID names this create.
	AttemptID string `json:"attemptID"`
	// Key is the key of the object that the create asked for. The spec can change before the operator
	// knows the result, so the search for the object uses this key.
	Key string `json:"key"`
	// Time is the time of Buildkite just before the create.
	Time metav1.Time `json:"time"`
}

// Difference is one field whose value in Buildkite is not the declared one.
type Difference struct {
	// Field is the name of the field in the spec.
	Field string `json:"field"`
	// Declared is the value in the spec. It is empty for a secret field.
	//
	// +optional
	Declared string `json:"declared,omitempty"`
	// Actual is the value in Buildkite. It is empty for a secret field.
	//
	// +optional
	Actual string `json:"actual,omitempty"`
}

// ManagedStatus holds the fields that every kind has in its status.
type ManagedStatus struct {
	// ExternalID is the ID that Buildkite gave to the object.
	//
	// +optional
	ExternalID string `json:"externalID,omitempty"`
	// GraphQLID is the ID of the object in the GraphQL API of Buildkite.
	//
	// +optional
	GraphQLID string `json:"graphqlID,omitempty"`
	// Ownership says how the resource got its object.
	//
	// +optional
	Ownership Ownership `json:"ownership,omitempty"`
	// PendingCreate is present while the result of a create is not saved.
	//
	// +optional
	PendingCreate *PendingCreate `json:"pendingCreate,omitempty"`
	// ObservedGeneration is the generation of the spec that this status describes.
	//
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// LastDriftCheck is the time of the last comparison of the object with the spec.
	//
	// +optional
	LastDriftCheck *metav1.Time `json:"lastDriftCheck,omitempty"`
	// Differences lists the fields of an observe-only resource that differ from Buildkite.
	//
	// +listType=atomic
	// +optional
	Differences []Difference `json:"differences,omitempty"`
	// Conditions has the condition Ready and the condition Synced.
	//
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// NamespacesFrom says which namespaces can use a shared object.
//
// +kubebuilder:validation:Enum=None;All;Selector
type NamespacesFrom string

const (
	// NamespacesNone allows no namespace.
	NamespacesNone NamespacesFrom = "None"
	// NamespacesAll allows every namespace.
	NamespacesAll NamespacesFrom = "All"
	// NamespacesSelector allows the namespaces whose labels match the selector.
	NamespacesSelector NamespacesFrom = "Selector"
)

// AllowedNamespaces names the namespaces whose resources can refer to a cluster-scoped resource.
//
// +kubebuilder:validation:XValidation:rule="(has(self.from) && self.from == 'Selector') == has(self.selector)",message="selector is required with from: Selector, and not allowed without it"
type AllowedNamespaces struct {
	// From is None, All, or Selector.
	//
	// +kubebuilder:default=None
	// +optional
	From NamespacesFrom `json:"from,omitempty"`
	// Selector matches the labels of a namespace. The label kubernetes.io/metadata.name holds its name.
	//
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}
