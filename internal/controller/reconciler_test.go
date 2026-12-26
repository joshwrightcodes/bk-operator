// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

const (
	yes = metav1.ConditionTrue
	no  = metav1.ConditionFalse
)

func TestAResourceCreatesItsObjectOnceAndThenChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))

	first := h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	status := h.queue("a").Status
	if status.ExternalID != h.queues.things[0].id || status.GraphQLID == "" ||
		status.Ownership != v1alpha1.OwnershipCreated || status.PendingCreate != nil || status.ObservedGeneration != 1 {
		t.Errorf("the status is %+v", status)
	}

	if first.RequeueAfter < interval*9/10 || first.RequeueAfter > interval*11/10 {
		t.Errorf("the next check is after %s, want about %s", first.RequeueAfter, interval)
	}

	version := h.queue("a").ResourceVersion
	reads := len(h.queues.reads)
	h.settle("a")

	if h.queue("a").ResourceVersion != version || len(h.queues.reads) != reads {
		t.Error("a pass without a change reads Buildkite or writes the status")
	}

	h.expectWrites("create a")
}

func TestAChangeOfTheSpecReachesBuildkite(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")
	h.edit("a", func(q *queue) { q.Spec.Text = ptr.To("new") })
	h.settle("a")

	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a", "update "+h.queue("a").Status.ExternalID)

	if got := h.queues.things[0].text; got != "new" {
		t.Errorf("the object has %q", got)
	}
}

func TestDriftIsCorrectedAndAFieldThatTheSpecLeavesOutIsNot(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.apply(newQueue("b", func(q *queue) { q.Spec.Text = nil }))
	h.settle("a")
	h.settle("b")

	h.queues.things[0].text = "by hand"
	h.queues.things[1].text = "by hand"
	h.advance(2 * interval)
	h.settle("a")
	h.settle("b")

	if a, b := h.queues.things[0].text, h.queues.things[1].text; a != "declared" || b != "by hand" {
		t.Errorf("the objects have %q and %q", a, b)
	}

	h.expectEvent("DriftCorrected")
}

func (h *harness) expectEvent(reason string) {
	h.Helper()

	var all []string

	for {
		select {
		case text := <-h.events.Events:
			all = append(all, text)
		default:
			if !slices.ContainsFunc(all, func(text string) bool { return strings.Contains(text, reason) }) {
				h.Errorf("the events are %q, want one about %s", all, reason)
			}

			return
		}
	}
}

func TestADriftCheckUsesTheSnapshotAndTrustsOnlyItsOwnRead(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	id := h.queue("a").Status.ExternalID
	reads := len(h.queues.reads)
	reading := func(text string, found bool) {
		h.snapshot.readings[id] = buildkite.Reading[thing]{Object: thing{id: id, text: text}, Found: found, At: h.clock.Now()}
	}

	// The snapshot agrees with the spec, so no read of the object is necessary.
	h.advance(interval)
	reading("declared", true)
	h.settle("a")

	if len(h.queues.reads) != reads {
		t.Errorf("a snapshot without a difference led to the reads %q", h.queues.reads[reads:])
	}

	if last := h.queue("a").Status.LastDriftCheck; !last.Time.Equal(h.clock.Now()) {
		t.Errorf("the last check is %s, want the time of the snapshot", last)
	}

	// The snapshot is wrong, in two ways, and the object is as declared.
	for _, found := range []bool{true, false} {
		h.advance(interval)
		reading("old", found)
		h.settle("a")
		h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	}

	h.expectWrites("create a")

	// The snapshot is older than the last write.
	h.advance(interval)
	reading("declared", true)
	h.advance(time.Second)
	h.edit("a", func(q *queue) { q.Spec.Text = ptr.To("new") })
	h.settle("a")
	h.settle("a")

	if got := h.queues.things[0].text; got != "new" {
		t.Errorf("an old snapshot undid a change: %q", got)
	}
}

func TestARestartDoesNotReadEveryObject(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")
	h.advance(3 * interval)
	h.restart()

	reads := len(h.queues.reads)

	if wait := h.settle("a").RequeueAfter; wait > 2*localRetry {
		t.Errorf("the next look at the snapshot is after %s", wait)
	}

	if len(h.queues.reads) != reads {
		t.Error("the operator reads the object before the snapshot had time to fill")
	}

	h.advance(2 * interval)
	h.settle("a")

	if len(h.queues.reads) == reads {
		t.Error("without a snapshot, the drift check never happens")
	}
}

func TestAMissingObjectIsReportedAndNotCreatedAgain(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	lost := h.queues.things
	h.queues.things = nil

	for range 3 {
		h.advance(2 * interval)
		h.settle("a")
		h.expect("a", no, no, v1alpha1.ReasonExternalObjectMissing)
	}

	h.expectWrites("create a")

	// The credential has its access back.
	h.queues.things = lost
	h.advance(2 * interval)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
}

func TestARefusalIsReportedWithTheMessageOfBuildkite(t *testing.T) {
	h := newHarness(t)
	h.queues.refuse = func(request string) error {
		if strings.HasPrefix(request, "create") {
			return errRefused
		}

		return nil
	}
	h.apply(newQueue("a"))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonRequestRefused)

	if h.queue("a").Status.PendingCreate != nil {
		t.Error("a refused create leaves its record")
	}

	if message := h.queue("a").Status.Conditions[0].Message; !strings.Contains(message, errRefused.Message) {
		t.Errorf("the message is %q", message)
	}

	h.queues.refuse = nil
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
}

func TestTheRateLimitDelaysAChangeAndDoesNotHideAGoodState(t *testing.T) {
	h := newHarness(t)
	limit := func(string) error { return &buildkite.RateLimitedError{RetryAfter: 40 * time.Second} }

	h.queues.refuse = limit
	h.apply(newQueue("a"))

	if wait := h.settle("a").RequeueAfter; wait < 40*time.Second || wait > 44*time.Second {
		t.Errorf("the next pass is after %s, want the time of the limit", wait)
	}

	h.expect("a", no, no, v1alpha1.ReasonRateLimited)

	h.queues.refuse = nil
	h.settle("a")
	h.queues.refuse = limit
	h.advance(2 * interval)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
}

func TestAnErrorOfBuildkiteIsRetriedWithTheBackOffOfTheQueue(t *testing.T) {
	h := newHarness(t)
	h.queues.refuse = func(string) error { return errLost }
	h.apply(newQueue("a"))

	if _, err := h.reconcile("a"); !errors.Is(err, errLost) {
		t.Errorf("err = %v, want the lost connection", err)
	}

	h.expect("a", no, no, v1alpha1.ReasonRequestFailed)
}

func TestAnUpdateThatBuildkiteIgnoresDoesNotRepeat(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	h.queues.ignores = true
	h.edit("a", func(q *queue) { q.Spec.Text = ptr.To("new") })

	if wait := h.settle("a").RequeueAfter; wait < interval/2 {
		t.Errorf("the operator tries again after %s", wait)
	}

	h.expect("a", yes, no, v1alpha1.ReasonRequestRefused)
}

func TestAnObjectWithTheKeyStopsTheCreateAndIsNotShown(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("a", "secret of another team")
	h.apply(newQueue("a"))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonAlreadyExists)
	h.expectWrites()

	status := h.queue("a").Status
	if status.ExternalID != "" || strings.Contains(status.Conditions[0].Message, id) ||
		strings.Contains(status.Conditions[0].Message, "secret") {
		t.Errorf("the status shows the object: %+v", status)
	}
}

func TestAdoptionNeedsThePermissionForThisObject(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("a", "old")
	h.settings.Observe.AllowedNamespaces = []string{namespace}
	h.apply(newQueue("a", naming(id)))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonAdoptionNotAllowed)

	if len(h.queues.reads) > 0 || h.queue("a").Status.ExternalID != "" {
		t.Errorf("without a permission, the operator reads %q", h.queues.reads)
	}

	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{id}}}
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("update " + id)

	// The platform team can remove the entry after the adoption.
	h.settings.Adoption.Allowed = nil
	h.edit("a", func(q *queue) { q.Spec.Text = ptr.To("new") })
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	if got := h.queue("a").Status.Ownership; got != v1alpha1.OwnershipAdopted {
		t.Errorf("the ownership is %q", got)
	}
}

func TestTwoResourcesCannotHaveOneObject(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("x", "declared")
	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{id}}}
	h.apply(newQueue("a", naming(id)))
	h.apply(newQueue("b", naming(id)))
	h.settle("a")
	h.settle("b")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expect("b", no, no, v1alpha1.ReasonOwnershipConflict)

	// After a restart, the owner keeps the object, also if the other resource comes first.
	h.restart()
	h.settle("b")
	h.expect("b", no, no, v1alpha1.ReasonOwnershipConflict)

	// The deletion of the second resource does not reach the object.
	h.remove(h.queue("b"))
	h.settle("b")
	h.expectWrites()

	if !h.gone("b") {
		t.Error("the second resource is still there")
	}
}

func TestAResourceThatOwnsAnObjectCannotMoveToAnother(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	second := h.queues.add("x", "x")
	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{second}}}
	h.edit("a", naming(second))
	h.settle("a")
	h.expect("a", yes, no, v1alpha1.ReasonOwnershipConflict)
	h.expectWrites("create a")
}

func TestObserveOnlyReportsDifferencesAndNeverWrites(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("a", "actual")
	h.apply(newQueue("a", observing))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonObserveNotAllowed)

	if len(h.queues.reads) > 0 {
		t.Errorf("without a permission, the operator reads %q", h.queues.reads)
	}

	h.settings.Observe.AllowedNamespaces = []string{namespace}
	h.settle("a")
	h.expect("a", yes, no, v1alpha1.ReasonDriftDetected)

	want := []v1alpha1.Difference{{Field: "text", Declared: "declared", Actual: "actual"}}
	if status := h.queue("a").Status; !slices.Equal(status.Differences, want) ||
		status.ExternalID != id || status.Ownership != v1alpha1.OwnershipObserved {
		t.Errorf("the status is %+v", status)
	}

	h.queues.things[0].text = "declared"
	h.advance(2 * interval)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	if left := h.queue("a").Status.Differences; len(left) > 0 {
		t.Errorf("the differences are still %v", left)
	}

	h.remove(h.queue("a"))
	h.settle("a")
	h.expectWrites()

	if !h.gone("a") {
		t.Error("the resource is still there")
	}
}

func TestObserveOnlyByKeyNeedsExactlyOneObject(t *testing.T) {
	h := newHarness(t)
	h.settings.Observe.AllowedNamespaces = []string{namespace}
	h.apply(newQueue("a", observing))
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonExternalObjectMissing)

	h.queues.add("a", "declared")
	h.queues.add("a", "declared")
	h.settle("a")
	h.expect("a", no, no, v1alpha1.ReasonAlreadyExists)
	h.expectWrites()
}

func TestTheChangeFromObserveOnlyToFullIsAnAdoption(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("a", "actual")
	h.settings.Observe.AllowedNamespaces = []string{namespace}
	h.apply(newQueue("a", observing))
	h.settle("a")

	h.edit("a", func(q *queue) { q.Spec.ManagementPolicy = v1alpha1.ManagementFull })
	h.settle("a")
	h.expect("a", yes, no, v1alpha1.ReasonAlreadyExists)

	h.edit("a", naming(id))
	h.settle("a")
	h.expect("a", yes, no, v1alpha1.ReasonAdoptionNotAllowed)
	h.expectWrites()

	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{id}}}
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("update " + id)
}

func TestAChangeToFullWithADeletionAtOnceWritesNothing(t *testing.T) {
	h := newHarness(t)
	id := h.queues.add("a", "actual")
	h.settings.Observe.AllowedNamespaces = []string{namespace}
	h.apply(newQueue("a", observing, naming(id)))
	h.settle("a")

	h.edit("a", func(q *queue) { q.Spec.ManagementPolicy = v1alpha1.ManagementFull })
	h.remove(h.queue("a"))
	h.settle("a")
	h.expectWrites()

	if !h.gone("a") {
		t.Error("the resource is still there")
	}
}

func TestAChangeToObserveOnlyGivesTheObjectUp(t *testing.T) {
	h := newHarness(t)
	h.apply(newQueue("a"))
	h.settle("a")

	id := h.queue("a").Status.ExternalID
	h.edit("a", observing)
	h.settle("a")
	h.expect("a", yes, yes, v1alpha1.ReasonInSync)

	// Another resource can take the object now.
	h.settings.Adoption.Allowed = []settings.AdoptionEntry{{Namespace: namespace, ExternalIDs: []string{id}}}
	h.apply(newQueue("b", naming(id)))
	h.settle("b")
	h.expect("b", yes, yes, v1alpha1.ReasonInSync)
	h.expectWrites("create a")
}

func TestABrokenStatusWriteFailsThePass(t *testing.T) {
	h := newHarness(t)
	broken := errors.New("the API server is away")
	h.failStatus = func(client.Object) error { return broken }
	h.apply(newQueue("a"))

	if _, err := h.reconcile("a"); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}

	// The record of the create was not saved, so the create must not start.
	h.expectWrites()
}
