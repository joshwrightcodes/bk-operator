// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
)

func TestTheDeletionPolicyDecides(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(*harness)
		deleted bool
	}{
		"delete":                               {func(*harness) {}, true},
		"orphan":                               {func(h *harness) { h.edit("a", func(q *queue) { q.Spec.DeletionPolicy = v1alpha1.DeletionOrphan }) }, false},
		"orphan all":                           {func(h *harness) { h.settings.Deletion.OrphanAll = true }, false},
		"observe-only, which no pass has seen": {func(h *harness) { h.edit("a", observing) }, false},
		"the definition is being deleted": {func(h *harness) {
			h.uncached.definition.DeletionTimestamp = &metav1.Time{Time: h.clock.Now()}
		}, false},
		"the definition is gone": {func(h *harness) { h.uncached.definition = nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.apply(newQueue("a"))
			h.settle("a")
			test.prepare(h)
			h.remove(h.queue("a"))
			h.settle("a")

			if !h.gone("a") {
				t.Error("the resource is still there")
			}

			if deleted := len(h.queues.things) == 0; deleted != test.deleted {
				t.Errorf("deleted = %t, want %t", deleted, test.deleted)
			}
		})
	}
}

func TestADeletionWaitsWhenTheDefinitionCannotBeRead(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")
	h.uncached.err = errors.New("the API server is away")
	h.remove(h.queue("a"))

	if _, err := h.reconcile("a"); err == nil {
		t.Error("the pass succeeds")
	}

	h.expectWrites("create a")
}

func TestAnObjectThatIsAlreadyGoneCountsAsDeleted(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")
	h.queues.things = nil
	h.remove(h.queue("a"))
	h.settle("a")

	if !h.gone("a") {
		t.Error("the resource is still there")
	}
}

func TestTheLimitHoldsDeletionsAcrossARestart(t *testing.T) {
	h := newHarness(t)
	h.settings.Deletion.MaxPerHour = 2

	names := []string{"a", "b", "c", "d"}
	for _, name := range names {
		h.apply(newQueue(name))
		h.settle(name)
	}

	for _, name := range names {
		h.remove(h.queue(name))
	}

	for range 2 {
		for _, name := range names {
			h.settle(name)
		}

		h.restart()
	}

	if len(h.queues.things) != 2 {
		t.Fatalf("%d objects are left, want 2", len(h.queues.things))
	}

	h.expect("c", yes, no, v1alpha1.ReasonDeletionHeld)

	// A user can keep the object of a deletion that waits, and an hour later the other one goes.
	h.edit("c", func(q *queue) { q.Spec.DeletionPolicy = v1alpha1.DeletionOrphan })
	h.settle("c")
	h.advance(61 * time.Minute)
	h.settle("d")

	if !h.gone("c") || !h.gone("d") || len(h.queues.things) != 1 || h.queues.things[0].key != "c" {
		t.Errorf("the objects are %+v", h.queues.things)
	}
}

func TestARefusedDeletionDoesNotUseTheLimit(t *testing.T) {
	h := newHarness(t)
	h.settings.Deletion.MaxPerHour = 1
	h.queues.refuse = func(request string) error {
		if strings.HasPrefix(request, "delete") {
			return errRefused
		}

		return nil
	}

	for _, name := range []string{"a", "b"} {
		h.apply(newQueue(name))
		h.settle(name)
		h.remove(h.queue(name))
		h.settle(name)
		h.expect(name, yes, no, v1alpha1.ReasonRequestRefused)
	}

	h.queues.refuse = nil
	h.settle("b")

	if !h.gone("b") {
		t.Error("the refused deletions used the limit")
	}
}

func TestADeletionFindsTheObjectOfAnInterruptedCreate(t *testing.T) {
	h := newHarness(t)
	h.queues.lose = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")
	h.queues.lose = nil
	h.remove(h.queue("a"))
	h.settle("a")

	if !h.gone("a") || len(h.queues.things) != 0 {
		t.Errorf("the objects are %+v", h.queues.things)
	}
}

func TestADeletionNeverTouchesAnObjectWithoutProof(t *testing.T) {
	h := newHarness(t)
	h.queues.lose = loseCreate
	h.apply(newQueue("a"))
	h.settle("a")
	h.queues.lose = nil
	h.queues.add("a", "by hand")
	h.remove(h.queue("a"))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonCreateUncertain)
	h.expectWrites("create a")
}

func TestLostAccessToEveryObjectCreatesNothing(t *testing.T) {
	h := newHarness(t)

	for i := range 20 {
		name := fmt.Sprintf("q%d", i)
		h.apply(newQueue(name))
		h.settle(name)
	}

	writes := len(h.queues.writes)
	h.queues.refuse = func(string) error { return errNotFound }
	h.advance(2 * interval)

	for i := range 20 {
		name := fmt.Sprintf("q%d", i)
		h.settle(name)

		if synced := meta.FindStatusCondition(h.queue(name).Status.Conditions, v1alpha1.ConditionSynced); synced.Reason != v1alpha1.ReasonExternalObjectMissing {
			t.Errorf("the reason of %s is %s", name, synced.Reason)
		}
	}

	if len(h.queues.writes) != writes {
		t.Errorf("the operator wrote %q", h.queues.writes[writes:])
	}
}
