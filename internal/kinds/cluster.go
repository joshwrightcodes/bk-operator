// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package kinds

import (
	"context"
	"strings"

	api "github.com/buildkite/go-buildkite/v5"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/controller"
)

// clusters is the adapter of the kind Cluster.
type clusters struct{ client *buildkite.Client }

func newCluster() *v1alpha1.Cluster { return &v1alpha1.Cluster{} }

func newClusterList() client.ObjectList { return &v1alpha1.ClusterList{} }

// References returns nothing, because a cluster refers to no other object.
func (clusters) References(*v1alpha1.Cluster) []controller.Reference { return nil }

// Key returns the name of the cluster.
func (clusters) Key(resource *v1alpha1.Cluster) string { return resource.Spec.Name }

// Identify returns the IDs and the age of a cluster.
func (clusters) Identify(cluster api.Cluster) controller.Identity {
	return identity(cluster.ID, cluster.GraphQLID, cluster.CreatedAt)
}

// Compare returns the declared fields that differ.
func (clusters) Compare(declared controller.Declared[*v1alpha1.Cluster], cluster api.Cluster) []v1alpha1.Difference {
	spec := declared.Resource.Spec

	var found differences

	found.text("name", &spec.Name, cluster.Name)
	found.text("description", spec.Description, cluster.Description)
	found.text("emoji", spec.Emoji, cluster.Emoji)

	// The case of a hexadecimal colour means nothing.
	if spec.Color != nil && !strings.EqualFold(*spec.Color, cluster.Color) {
		found.text("color", spec.Color, cluster.Color)
	}

	return found
}

// Record does nothing, because the status of a cluster has only the shared fields.
func (clusters) Record(*v1alpha1.Cluster, api.Cluster) {}

// Get reads a cluster.
func (c clusters) Get(ctx context.Context, _ controller.Declared[*v1alpha1.Cluster], id string) (api.Cluster, error) {
	cluster, _, err := c.client.REST.Clusters.Get(ctx, c.client.Organization(), id)

	return cluster, err
}

// Find returns the clusters with the name.
func (c clusters) Find(ctx context.Context, _ controller.Declared[*v1alpha1.Cluster], name string) ([]api.Cluster, error) {
	return find(ctx, c.pages(), func(cluster api.Cluster) bool { return cluster.Name == name })
}

// Create creates a cluster with every declared field.
func (c clusters) Create(ctx context.Context, declared controller.Declared[*v1alpha1.Cluster]) (api.Cluster, error) {
	spec := declared.Resource.Spec

	cluster, _, err := c.client.REST.Clusters.Create(ctx, c.client.Organization(), api.ClusterCreate{
		Name:        spec.Name,
		Description: text(spec.Description),
		Emoji:       text(spec.Emoji),
		Color:       text(spec.Color),
	})

	return cluster, err
}

// Update sends the fields that differ.
func (c clusters) Update(
	ctx context.Context, declared controller.Declared[*v1alpha1.Cluster], cluster api.Cluster, found []v1alpha1.Difference,
) (api.Cluster, error) {
	spec := declared.Resource.Spec

	var change api.ClusterUpdate

	for _, difference := range found {
		switch difference.Field {
		case "name":
			change.Name = api.Some(spec.Name)
		case "description":
			change.Description = api.Some(text(spec.Description))
		case "emoji":
			change.Emoji = api.Some(text(spec.Emoji))
		case "color":
			change.Color = api.Some(text(spec.Color))
		}
	}

	updated, _, err := c.client.REST.Clusters.Update(ctx, c.client.Organization(), cluster.ID, change)

	return updated, err
}

// Delete deletes a cluster. Buildkite refuses it while the cluster still has objects.
func (c clusters) Delete(ctx context.Context, _ controller.Declared[*v1alpha1.Cluster], id string) error {
	_, err := c.client.REST.Clusters.Delete(ctx, c.client.Organization(), id)

	return err
}

func (c clusters) pages() buildkite.PageFunc[api.Cluster] {
	return buildkite.RESTPages(func(ctx context.Context, page api.ListOptions) ([]api.Cluster, *api.Response, error) {
		return c.client.REST.Clusters.List(ctx, c.client.Organization(), &api.ClustersListOptions{ListOptions: page})
	})
}
