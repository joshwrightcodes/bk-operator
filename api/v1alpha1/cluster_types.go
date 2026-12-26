// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ClusterSpec is the declared state of a Buildkite cluster. The operator does not manage an optional
// field that the spec leaves out. An empty value clears the field in Buildkite.
//
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.externalID) || (has(self.externalID) && self.externalID == oldSelf.externalID)",message="externalID cannot change after it is set"
type ClusterSpec struct {
	ManagementSpec `json:",inline"`

	// DeletionPolicy is Delete to delete the cluster with the resource, or Orphan to leave it.
	//
	// +kubebuilder:validation:Enum=Delete;Orphan
	// +kubebuilder:default=Delete
	// +optional
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
	// AllowedNamespaces names the namespaces whose resources can use this cluster. The default allows
	// none.
	//
	// +optional
	AllowedNamespaces *AllowedNamespaces `json:"allowedNamespaces,omitempty"`

	// Name is the name of the cluster in Buildkite. The operator finds the cluster by it.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self.trim() == self",message="name cannot start or end with white space"
	Name string `json:"name"`
	// Description says what the cluster is for.
	//
	// +optional
	Description *string `json:"description,omitempty"`
	// Emoji is an emoji, such as ":rocket:" or the character itself.
	//
	// +kubebuilder:validation:XValidation:rule="self.trim() == self",message="emoji cannot start or end with white space"
	// +optional
	Emoji *string `json:"emoji,omitempty"`
	// Color is a hexadecimal colour, such as "#BADA55".
	//
	// +kubebuilder:validation:Pattern=`^(#[0-9A-Fa-f]{6})?$`
	// +optional
	Color *string `json:"color,omitempty"`
}

// ClusterStatus is the state of a Buildkite cluster that the operator last saw.
type ClusterStatus struct {
	ManagedStatus `json:",inline"`
}

// Cluster is a Buildkite cluster: a set of queues, agent tokens, and secrets that pipelines use.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,categories=buildkite
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Synced",type=string,JSONPath=`.status.conditions[?(@.type=="Synced")].status`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.conditions[?(@.type=="Synced")].reason`
// +kubebuilder:printcolumn:name="External ID",type=string,priority=1,JSONPath=`.status.externalID`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Cluster struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ClusterSpec `json:"spec"`
	// +optional
	Status ClusterStatus `json:"status,omitempty"`
}

// ClusterList is a list of Cluster resources.
//
// +kubebuilder:object:root=true
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Cluster `json:"items"`
}

// Management returns the shared part of the spec.
func (c *Cluster) Management() *ManagementSpec { return &c.Spec.ManagementSpec }

// Managed returns the shared part of the status.
func (c *Cluster) Managed() *ManagedStatus { return &c.Status.ManagedStatus }

// OnDelete returns the deletion policy.
func (c *Cluster) OnDelete() DeletionPolicy { return c.Spec.DeletionPolicy }

// Consent returns the namespaces that can use the cluster.
func (c *Cluster) Consent() *AllowedNamespaces { return c.Spec.AllowedNamespaces }

func init() {
	SchemeBuilder.Register(func(scheme *runtime.Scheme) error {
		scheme.AddKnownTypes(GroupVersion, &Cluster{}, &ClusterList{})

		return nil
	})
}
