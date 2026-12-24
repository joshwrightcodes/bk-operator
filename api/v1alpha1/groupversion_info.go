// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package v1alpha1 holds the first version of the API of bk-operator. A kind has a file of its own,
// and registers its types with SchemeBuilder.
//
// +kubebuilder:object:generate=true
// +groupName=buildkite.wright.codes
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the API group and the version of every kind in this package.
	GroupVersion = schema.GroupVersion{Group: "buildkite.wright.codes", Version: "v1alpha1"}

	// SchemeBuilder collects the types of this package.
	SchemeBuilder = runtime.NewSchemeBuilder(addMetaTypes)

	// AddToScheme adds the types of this package to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

// addMetaTypes registers the options of the list, watch, and delete calls for the group.
func addMetaTypes(scheme *runtime.Scheme) error {
	metav1.AddToGroupVersion(scheme, GroupVersion)

	return nil
}
