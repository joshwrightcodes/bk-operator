//go:build integration

// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package integration

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	eventsv1 "k8s.io/api/events/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

func TestTheLifeOfACluster(t *testing.T) {
	i := newInstall(t)
	i.start()
	i.create("life", v1alpha1.ClusterSpec{Name: "Life", Description: new("first"), Color: new("#bada55")})

	resource := i.waitFor("life", v1alpha1.ReasonInSync)
	actual := i.buildkite.Clusters()

	if len(actual) != 1 || actual[0].ID != resource.Status.ExternalID || actual[0].Name != "Life" ||
		*actual[0].Description != "first" || resource.Status.Ownership != v1alpha1.OwnershipCreated {
		t.Fatalf("Buildkite has %+v, and the status is %+v", actual, resource.Status)
	}

	i.mustEdit("life", func(c *v1alpha1.Cluster) {
		c.Spec.Name = "New life"
		c.Spec.Description = new("")
	})
	i.waitFor("life", v1alpha1.ReasonInSync)

	changed := i.buildkite.Clusters()[0]
	if changed.Name != "New life" || (changed.Description != nil && *changed.Description != "") || *changed.Color != "#bada55" {
		t.Errorf("after the change, Buildkite has %+v", changed)
	}

	i.remove("life")
	i.waitUntilGone("life")

	if left := i.buildkite.Clusters(); len(left) > 0 {
		t.Errorf("after the deletion, Buildkite has %+v", left)
	}

	// One event for each write.
	for _, reason := range []string{"Created", "Updated", "Deleted"} {
		eventually(t, "one event "+reason, func() bool {
			var events eventsv1.EventList
			if err := i.client.List(t.Context(), &events, client.InNamespace("default")); err != nil {
				t.Fatal(err)
			}

			count := 0

			for _, event := range events.Items {
				if event.Regarding.Name == "life" && event.Reason == reason {
					count++
				}
			}

			return count == 1
		})
	}

	if writes := i.buildkite.Writes(); len(writes) != 3 {
		t.Errorf("the writes are %+v, want a create, an update, and a delete", writes)
	}
}

func TestDriftIsCorrectedAfterTheNextBatchedRead(t *testing.T) {
	i := newInstall(t)
	run := i.start()
	i.create("drift", v1alpha1.ClusterSpec{Name: "Drift", Description: new("declared")})
	id := i.waitFor("drift", v1alpha1.ReasonInSync).Status.ExternalID
	run.stop()

	i.buildkite.EditCluster(id, func(c *fakebuildkite.Cluster) {
		c.Description = new("by hand")
		c.Emoji = new(":rocket:")
	})
	i.start()

	// The batched read runs at the start. The annotation starts a pass, which would come after a minute.
	poke := 0

	eventually(t, "the description to be restored", func() bool {
		poke++
		i.mustEdit("drift", func(c *v1alpha1.Cluster) {
			metav1.SetMetaDataAnnotation(&c.ObjectMeta, "example.org/poke", strings.Repeat("x", poke))
		})

		return *i.buildkite.Clusters()[0].Description == "declared"
	})

	if emoji := i.buildkite.Clusters()[0].Emoji; emoji == nil || *emoji != ":rocket:" {
		t.Error("the operator changed a field that the spec leaves out")
	}
}

func TestAnObserveOnlyClusterIsComparedAndThenTakenOver(t *testing.T) {
	i := newInstall(t)
	existing := i.buildkite.AddCluster(fakebuildkite.Cluster{Name: "Existing", Description: new("actual")})
	i.start()
	i.create("existing", v1alpha1.ClusterSpec{
		ManagementSpec: v1alpha1.ManagementSpec{ManagementPolicy: v1alpha1.ManagementObserveOnly, ExternalID: existing.ID},
		Name:           "Existing", Description: new("declared"),
	})

	got := i.waitFor("existing", v1alpha1.ReasonDriftDetected).Status.Differences
	if len(got) != 1 || got[0] != (v1alpha1.Difference{Field: "description", Declared: "declared", Actual: "actual"}) {
		t.Errorf("the differences are %+v", got)
	}

	if writes := i.buildkite.Writes(); len(writes) > 0 {
		t.Fatalf("the operator wrote %+v", writes)
	}

	i.mustEdit("existing", func(c *v1alpha1.Cluster) { c.Spec.ManagementPolicy = v1alpha1.ManagementFull })

	if got := i.waitFor("existing", v1alpha1.ReasonInSync).Status; got.Ownership != v1alpha1.OwnershipAdopted {
		t.Errorf("the ownership is %q", got.Ownership)
	}

	i.mustEdit("existing", func(c *v1alpha1.Cluster) { c.Spec.DeletionPolicy = v1alpha1.DeletionOrphan })
	i.remove("existing")
	i.waitUntilGone("existing")

	if left := i.buildkite.Clusters(); len(left) != 1 || *left[0].Description != "declared" {
		t.Errorf("Buildkite has %+v", left)
	}
}

func TestAStopDuringACreateLeadsToOneCluster(t *testing.T) {
	i := newInstall(t)
	i.buildkite.Inject(fakebuildkite.Fault{Method: http.MethodPost, AfterEffect: true})
	run := i.start()
	i.create("once", v1alpha1.ClusterSpec{Name: "Once"})
	eventually(t, "the create to reach Buildkite", func() bool { return len(i.buildkite.Clusters()) == 1 })
	run.stop()
	i.start()
	i.waitFor("once", v1alpha1.ReasonInSync)

	if got := i.buildkite.Clusters(); len(got) != 1 {
		t.Errorf("Buildkite has %+v", got)
	}
}

func TestTheAPIServerRefusesASpecThatCannotWork(t *testing.T) {
	i := newInstall(t)
	id := "0193a3e8-0000-7000-8000-000000000000"
	valid := func() *v1alpha1.Cluster {
		return &v1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "valid"},
			Spec: v1alpha1.ClusterSpec{
				ManagementSpec: v1alpha1.ManagementSpec{ExternalID: id}, Name: "Valid", Color: new(""), Emoji: new(""),
			},
		}
	}

	for name, change := range map[string]func(*v1alpha1.ClusterSpec){
		"no name":                 func(s *v1alpha1.ClusterSpec) { s.Name = "" },
		"white space in the name": func(s *v1alpha1.ClusterSpec) { s.Name = " Valid" },
		"a colour by name":        func(s *v1alpha1.ClusterSpec) { s.Color = new("red") },
		"archive":                 func(s *v1alpha1.ClusterSpec) { s.DeletionPolicy = v1alpha1.DeletionArchive },
		"an ID that is no UUID":   func(s *v1alpha1.ClusterSpec) { s.ExternalID = "production" },
		"a selector without its mode": func(s *v1alpha1.ClusterSpec) {
			s.AllowedNamespaces = &v1alpha1.AllowedNamespaces{Selector: &metav1.LabelSelector{}}
		},
		"the mode without its selector": func(s *v1alpha1.ClusterSpec) {
			s.AllowedNamespaces = &v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesSelector}
		},
	} {
		resource := valid()
		change(&resource.Spec)

		if err := i.client.Create(t.Context(), resource); !apierrors.IsInvalid(err) {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
	}

	i.create("valid", valid().Spec)

	created, _ := i.get("valid")
	if created.Spec.ManagementPolicy != v1alpha1.ManagementFull || created.Spec.DeletionPolicy != v1alpha1.DeletionDelete ||
		created.Spec.Description != nil {
		t.Errorf("the defaults are %+v", created.Spec)
	}

	for _, other := range []string{"", "0193a3e8-0000-7000-8000-000000000001"} {
		err := i.edit("valid", func(c *v1alpha1.Cluster) { c.Spec.ExternalID = other })
		if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), "externalID cannot change") {
			t.Errorf("a change of externalID to %q: err = %v, want a refusal", other, err)
		}
	}
}

func TestADeletedDefinitionLeavesTheCluster(t *testing.T) {
	i := newInstall(t)
	i.start()
	i.create("kept", v1alpha1.ClusterSpec{Name: "Kept"})
	i.waitFor("kept", v1alpha1.ReasonInSync)

	kubernetes := definitionClient(t)
	definition := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "clusters.buildkite.wright.codes"},
	}

	t.Cleanup(func() {
		if _, err := envtest.InstallCRDs(cluster, envtest.CRDInstallOptions{Paths: []string{definitions}}); err != nil {
			t.Errorf("install the definitions again: %v", err)
		}
	})

	if err := kubernetes.Delete(t.Context(), definition); err != nil {
		t.Fatal(err)
	}

	eventually(t, "the definition to be gone", func() bool {
		return apierrors.IsNotFound(kubernetes.Get(t.Context(), client.ObjectKeyFromObject(definition), definition))
	})

	if got := i.buildkite.Clusters(); len(got) != 1 {
		t.Errorf("Buildkite has %+v, want the cluster", got)
	}
}

func definitionClient(t *testing.T) client.Client {
	t.Helper()

	scheme := apiextensionsScheme(t)

	kubernetes, err := client.New(cluster, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}

	return kubernetes
}

func TestTheInstallRefusesAnotherOrganizationAndAcceptsARename(t *testing.T) {
	i := newInstall(t)
	i.start().waitUntilReady()

	other := newInstall(t)
	other.namespace = i.namespace

	select {
	case err := <-other.start().done:
		if err == nil || !strings.Contains(err.Error(), "this install manages") {
			t.Errorf("err = %v, want one about the other organization", err)
		}
	case <-time.After(patience):
		t.Error("the operator runs with another organization")
	}

	if writes := other.buildkite.Writes(); len(writes) > 0 {
		t.Errorf("the operator wrote %+v", writes)
	}

	i.buildkite.RenameOrganization("renamed")
	i.configure("renamed", "")
	i.start().waitUntilReady()
}

func (r *running) waitUntilReady() {
	r.Helper()
	eventually(r.T, "the operator to be ready", func() bool { return answers(r.T, r.health, "/readyz") })
}

func TestANewTokenNeedsNoRestart(t *testing.T) {
	i := newInstall(t)
	i.start()
	i.create("token", v1alpha1.ClusterSpec{Name: "Token"})
	i.waitFor("token", v1alpha1.ReasonInSync)

	i.buildkite.SetTokens(fakebuildkite.DefaultToken, "second")

	if err := os.WriteFile(i.buildkite.TokenFile, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}

	i.buildkite.SetTokens("second")
	i.mustEdit("token", func(c *v1alpha1.Cluster) { c.Spec.Description = new("changed") })
	i.waitFor("token", v1alpha1.ReasonInSync)

	for _, request := range i.buildkite.Requests() {
		if request.Status >= http.StatusBadRequest {
			t.Errorf("Buildkite refused %+v", request)
		}
	}
}
