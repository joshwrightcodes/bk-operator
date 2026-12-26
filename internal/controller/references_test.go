// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

func newCluster(allowed *v1alpha1.AllowedNamespaces) *v1alpha1.Cluster {
	return &v1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "production"},
		Spec: v1alpha1.ClusterSpec{
			ManagementSpec: v1alpha1.ManagementSpec{ManagementPolicy: v1alpha1.ManagementFull},
			DeletionPolicy: v1alpha1.DeletionDelete, Name: "production", AllowedNamespaces: allowed,
		},
	}
}

func allowTeam(team string) *v1alpha1.AllowedNamespaces {
	return &v1alpha1.AllowedNamespaces{
		From:     v1alpha1.NamespacesSelector,
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"team": team}},
	}
}

func inCluster(q *queue) { q.Spec.ClusterRef = "production" }

func (h *harness) shared() *v1alpha1.Cluster {
	h.Helper()

	result := &v1alpha1.Cluster{}
	if err := h.cluster.Get(h.Context(), client.ObjectKey{Name: "production"}, result); err != nil {
		h.Fatal(err)
	}

	return result
}

func TestAReferenceWaitsForItsTarget(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a", inCluster))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonReferenceNotReady)

	h.apply(newCluster(&v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesAll}))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonReferenceNotReady)
	h.expectWrites()

	h.settleCluster("production")
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	if got := h.queues.things[0].parent; got != h.clusters.things[0].id {
		t.Errorf("the object is in the cluster %q", got)
	}
}

func TestConsent(t *testing.T) {
	for name, test := range map[string]struct {
		allowed *v1alpha1.AllowedNamespaces
		want    bool
	}{
		"nothing set":        {nil, false},
		"empty":              {&v1alpha1.AllowedNamespaces{}, false},
		"none":               {&v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesNone}, false},
		"all":                {&v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesAll}, true},
		"the labels match":   {allowTeam(namespace), true},
		"the labels differ":  {allowTeam(other), false},
		"no selector":        {&v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesSelector}, false},
		"a broken selector":  {allowTeam("not a label value!"), false},
		"a selector for all": {&v1alpha1.AllowedNamespaces{From: v1alpha1.NamespacesSelector, Selector: &metav1.LabelSelector{}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.apply(newCluster(test.allowed))
			h.settleCluster("production")
			h.apply(newQueue("a", inCluster))
			h.settle("a")

			if test.want {
				h.expect("a", yes, yes, v1alpha1.ReasonInSync)

				return
			}

			h.expect("a", no, no, v1alpha1.ReasonReferenceNotAllowed)

			if len(h.queues.reads)+len(h.queues.writes) > 0 {
				t.Errorf("without consent, the operator sends %q and %q", h.queues.reads, h.queues.writes)
			}
		})
	}
}

func TestTheEndOfTheConsentStopsTheWritesAndLeavesTheObject(t *testing.T) {
	h := newHarness(t)
	h.apply(newCluster(allowTeam(namespace)))
	h.settleCluster("production")
	h.apply(newQueue("a", inCluster))
	h.settle("a")

	cluster := h.shared()
	cluster.Spec.AllowedNamespaces = nil
	h.apply(cluster)
	h.edit("a", func(q *queue) { q.Spec.Text = new("changed") })
	h.settle("a")
	h.expect("a", yes, no, v1alpha1.ReasonReferenceNotAllowed)
	h.expectWrites("create a")

	// The resource can still remove what it made.
	h.remove(h.queue("a"))
	h.settle("a")

	if !h.gone("a") || len(h.queues.things) > 0 {
		t.Error("the deletion needs the consent")
	}
}

func TestARawIDNeedsThePermission(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a", func(q *queue) { q.Spec.ClusterID = "raw" }))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonReferenceNotAllowed)

	h.settings.RawIDs.AllowedNamespaces = []string{namespace}
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	if got := h.queues.things[0].parent; got != "raw" {
		t.Errorf("the object is in the cluster %q", got)
	}
}

func TestAFullResourceCannotHaveAnObserveOnlyParent(t *testing.T) {
	h := newHarness(t)
	h.settings.Observe.AllowedNamespaces = []string{namespace}
	parent := h.queues.add("parent", "declared")
	h.apply(newQueue("parent", observing))
	h.settle("parent")

	child := func(q *queue) { q.Spec.ParentRef = "parent" }
	h.apply(newQueue("a", child))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonParentObserveOnly)
	h.expectWrites()

	h.queues.add("b", "declared")
	h.apply(newQueue("b", child, observing))
	h.settle("b")
	h.expect("b", yes, yes, v1alpha1.ReasonInSync)

	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{parent}}}
	h.edit("parent", func(q *queue) {
		q.Spec.ManagementPolicy = v1alpha1.ManagementFull
		q.Spec.ExternalID = parent
	})
	h.settle("parent")
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
}

func TestAResourceThatOthersReferToIsNotDeleted(t *testing.T) {
	h := newHarness(t)
	h.apply(newCluster(allowTeam(namespace)))
	h.settleCluster("production")
	h.apply(newQueue("a", inCluster))
	h.settle("a")

	h.remove(h.shared())
	h.settleCluster("production")

	if len(h.clusters.things) != 1 {
		t.Fatal("the cluster is gone while a queue refers to it")
	}

	condition := h.shared().Status.Conditions
	if text := condition[len(condition)-1].Message + condition[0].Message; !strings.Contains(text, "Queue payments/a") {
		t.Errorf("the conditions do not name the queue: %+v", condition)
	}

	// A new resource cannot extend the wait.
	h.apply(newQueue("late", inCluster))
	h.settle("late")
	h.expect("late", no, no, v1alpha1.ReasonReferenceNotReady)
	h.remove(h.queue("late"))
	h.settle("late")

	h.remove(h.queue("a"))
	h.settle("a")
	h.settleCluster("production")

	if len(h.clusters.things) != 0 {
		t.Error("the cluster stays without a queue")
	}
}

func TestAResourceWithoutConsentDoesNotBlockADeletion(t *testing.T) {
	h := newHarness(t)
	h.apply(newCluster(allowTeam(other)))
	h.settleCluster("production")
	h.apply(newQueue("a", inCluster))
	h.settle("a")
	h.remove(h.shared())
	h.settleCluster("production")

	if len(h.clusters.things) != 0 {
		t.Error("a namespace without consent blocks the platform team")
	}
}
