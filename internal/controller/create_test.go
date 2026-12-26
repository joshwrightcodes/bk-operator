// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"errors"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
)

// loseCreate makes the answer to each create get lost, after Buildkite made the object.
func loseCreate(request string) error {
	if strings.HasPrefix(request, "create") {
		return errLost
	}

	return nil
}

func (h *harness) message(name string) string {
	h.Helper()

	if synced := meta.FindStatusCondition(h.queue(name).Status.Conditions, v1alpha1.ConditionSynced); synced != nil {
		return synced.Message
	}

	return ""
}

func TestALostAnswerLeadsToTheObjectAndNotToASecondOne(t *testing.T) {
	h := newHarness(t)
	h.queues.lose = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonCreateUncertain)

	h.restart()
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a")

	if got := h.queue("a").Status; got.Ownership != v1alpha1.OwnershipCreated || got.ExternalID != h.queues.things[0].id {
		t.Errorf("the status is %+v", got)
	}
}

func TestAStopBeforeTheIDIsSavedLeadsToTheObject(t *testing.T) {
	h := newHarness(t)

	// The process dies when it saves the ID: the write fails, and the resource cannot be read either.
	died := errors.New("the process stopped")
	h.failStatus = func(object client.Object) error {
		if object.(Resource).Managed().ExternalID == "" {
			return nil
		}

		h.uncached.Reader = brokenReader{died}

		return died
	}
	h.apply(newQueue("a"))

	ctx, cancel := contextWithTimeout(t, 2*time.Second)
	defer cancel()

	if _, err := h.queueKind.Reconcile(ctx, request("a")); err == nil {
		t.Fatal("the pass succeeds without its status")
	}

	h.failStatus = nil
	h.uncached.Reader = h.cluster
	h.restart()

	// The name in the spec changes before the operator starts again. The object still has the old one.
	h.edit("a", func(q *queue) { q.Spec.Name = "renamed" })
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a")
}

func TestACreateThatMadeNothingStartsAgainAfterADelay(t *testing.T) {
	h := newHarness(t)
	h.queues.refuse = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")

	h.queues.refuse = nil
	h.advance(recoveryDelay - time.Second)
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonCreateUncertain)
	h.expectWrites("create a")

	h.advance(time.Second)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a", "create a")

	if len(h.queues.things) != 1 {
		t.Errorf("Buildkite has %d objects", len(h.queues.things))
	}
}

func TestTwoNewObjectsNeedAPerson(t *testing.T) {
	h := newHarness(t)
	h.queues.lose = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")

	h.queues.lose = nil
	second := h.queues.add("a", "by hand")

	h.advance(2 * recoveryDelay)
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonCreateUncertain)

	if message := h.message("a"); !strings.Contains(message, second) || !strings.Contains(message, h.queues.things[0].id) {
		t.Errorf("the message does not name the objects: %q", message)
	}

	// A wrong attempt ID changes nothing.
	annotate := func(value string) {
		h.edit("a", func(q *queue) { q.Annotations = map[string]string{v1alpha1.RetryCreateAnnotation: value} })
	}
	annotate("another")
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonCreateUncertain)

	// The person removed both objects.
	h.queues.things = nil

	annotate(h.queue("a").Status.PendingCreate.AttemptID)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a", "create a")
}

func TestAnOlderObjectWithTheKeyIsNotTheResultOfTheCreate(t *testing.T) {
	h := newHarness(t)
	h.queues.refuse = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")

	h.queues.refuse = nil
	h.queues.add("a", "older")
	h.queues.things[0].created = h.clock.Now().Add(-time.Hour)

	h.advance(recoveryDelay)
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonAlreadyExists)
	h.expectWrites("create a")
}

func TestALostStatusDoesNotLeadToASecondObject(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	// A restore brings the spec back without the status.
	restored := h.queue("a")
	restored.Status = v1alpha1.ManagedStatus{}

	if err := h.cluster.Status().Update(t.Context(), restored); err != nil {
		t.Fatal(err)
	}

	h.restart()
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonAlreadyExists)
	h.expectWrites("create a")
}

func TestTwoResourcesWithOneKeyCreateOneObject(t *testing.T) {
	h := newHarness(t)
	h.queues.lose = loseCreate
	h.apply(newQueue("a"))
	h.apply(newQueue("b", func(q *queue) { q.Spec.Name = "a" }))
	h.settle("a")

	// The first create has no result yet, and the second resource wants the same key.
	h.settle("b")
	h.expect("b", no, no, v1alpha1.ReasonOwnershipConflict)
	h.settle("a")
	h.settle("b")
	h.expect("b", no, no, v1alpha1.ReasonAlreadyExists)
	h.expectWrites("create a")
}

func TestAConflictDuringTheSaveKeepsTheNewID(t *testing.T) {
	h := newHarness(t)

	disturbed := false
	h.failStatus = func(object client.Object) error {
		if !disturbed && object.(Resource).Managed().ExternalID != "" {
			disturbed = true
			// A user changes the spec at this moment, so the write of the status has an old version.
			h.edit("a", func(q *queue) { q.Spec.Text = new("changed meanwhile") })
		}

		return nil
	}
	h.apply(newQueue("a"))
	h.settle("a")
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a", "update "+h.queues.things[0].id)

	if got := h.queues.things[0].text; got != "changed meanwhile" {
		t.Errorf("the object has %q", got)
	}
}
