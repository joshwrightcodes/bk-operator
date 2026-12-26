// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/clock"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/ledger"
	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

// scope is the name of the telemetry of this package.
const scope = "github.com/joshwrightcodes/bk-operator/internal/controller"

// Shell holds what the reconcilers of all kinds share.
type Shell struct {
	// Client reads from the cache of the manager.
	Client client.Client
	// Uncached reads from the API server.
	Uncached client.Reader
	// Events records the events of the resources.
	Events events.EventRecorder
	// Settings returns the install settings, and the last valid ones with an error if the file is broken.
	Settings func() (settings.Settings, error)
	// Deletions counts the deletions of the install.
	Deletions *ledger.Deletions
	// Clock is the time source.
	Clock clock.PassiveClock

	kinds []kind
}

// kind is a reconciler without its type parameters.
type kind interface {
	// dependent returns the name of a resource that refers to the target.
	dependent(ctx context.Context, target Resource) (string, error)
	// count returns the numbers for the metrics.
	count(ctx context.Context) (count, error)
}

// Kind describes one kind to the shared reconciler.
type Kind[R Resource, O any] struct {
	// New returns an empty resource.
	New func() R
	// NewList returns an empty list of the resource.
	NewList func() client.ObjectList
	// Full is the adapter that can write to Buildkite.
	Full Adapter[R, O]
	// ReadOnly is the same adapter with a client that refuses each write.
	ReadOnly Adapter[R, O]
	// Snapshot is the batched read of the kind. Nil means that each drift check reads the object.
	Snapshot Snapshot[O]
}

// Reconciler moves the objects of one kind to their declared state.
type Reconciler[R Resource, O any] struct {
	*Shell
	Kind[R, O]

	client  client.Client
	kind    string
	claims  *claims
	started time.Time
	// captureDate gives the time at Buildkite. A test without HTTP replaces it.
	captureDate func(context.Context) (context.Context, func() time.Time)

	seedLock sync.Mutex
	seeded   bool

	// writes has the time of the last write to each object, so that an older snapshot is ignored.
	writes sync.Map
	// definitions remembers for a moment that the definition of the kind exists.
	definitionLock sync.Mutex
	definitionRead time.Time
}

// New returns the reconciler of a kind, and adds the kind to the shell.
func New[R Resource, O any](shell *Shell, description Kind[R, O]) (*Reconciler[R, O], error) {
	gvk, err := apiutil.GVKForObject(description.New(), shell.Client.Scheme())
	if err != nil {
		return nil, err
	}

	reconciler := &Reconciler[R, O]{
		Shell:   shell,
		Kind:    description,
		client:  shell.Client,
		kind:    gvk.Kind,
		claims:  newClaims(),
		started: shell.Clock.Now(),

		captureDate: buildkite.CaptureDate,
	}
	shell.kinds = append(shell.kinds, reconciler)

	return reconciler, nil
}

// pass is one reconcile of one resource.
type pass[R Resource, O any] struct {
	*Reconciler[R, O]

	settings settings.Settings
	owner    types.NamespacedName
	resource R
	// saved is the resource as the API server has it.
	saved R
	// adapter refuses writes if the resource is observe-only.
	adapter Adapter[R, O]
	parents map[string]string
	// settled says that nothing changed since the last check, so this pass is only a drift check.
	settled bool
}

// Reconcile handles one resource.
func (r *Reconciler[R, O]) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	ctx, span := otel.Tracer(scope).Start(ctx, "reconcile "+r.kind, trace.WithAttributes(
		attribute.String("k8s.resource.kind", r.kind),
		attribute.String("k8s.namespace.name", request.Namespace),
		attribute.String("k8s.resource.name", request.Name),
	))
	defer span.End()

	// The log sinks take the trace from this value.
	ctx = log.IntoContext(ctx, log.FromContext(ctx).WithValues("context", ctx))

	result, err := r.reconcile(ctx, request)

	switch {
	case apierrors.IsConflict(err):
		// The pass had an old copy of the resource. The next one has the new copy.
		return ctrl.Result{RequeueAfter: time.Second}, nil
	case err != nil:
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}

	return result, err
}

func (r *Reconciler[R, O]) reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	if err := r.seed(ctx); err != nil {
		return ctrl.Result{}, err
	}

	resource := r.New()

	if err := r.client.Get(ctx, request.NamespacedName, resource); err != nil {
		if apierrors.IsNotFound(err) {
			r.claims.release(request.NamespacedName)
		}

		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	current, err := r.Settings()
	if err != nil {
		log.FromContext(ctx).Error(err, "the settings are not valid, so the last valid ones stay in use")
	}

	p := &pass[R, O]{
		Reconciler: r,
		settings:   current,
		owner:      request.NamespacedName,
		resource:   resource,
		saved:      clone(resource),
		adapter:    r.Full,
		settled:    settled(resource),
	}

	if observeOnly(resource) {
		p.adapter = r.ReadOnly
	}

	if id := resource.Managed().ExternalID; id != "" {
		ctx = log.IntoContext(ctx, log.FromContext(ctx).WithValues("externalID", id))
	}

	return p.finish(ctx, p.run(ctx))
}

// seed claims the object of each resource before the first pass. The cache is complete at that time,
// because a controller waits for it before it starts its workers.
func (r *Reconciler[R, O]) seed(ctx context.Context) error {
	r.seedLock.Lock()
	defer r.seedLock.Unlock()

	if r.seeded {
		return nil
	}

	items, err := r.list(ctx)
	if err != nil {
		return err
	}

	// If two statuses name one object, the older resource keeps it at each start.
	slices.SortStableFunc(items, func(a, b R) int {
		return cmp.Or(a.GetCreationTimestamp().Compare(b.GetCreationTimestamp().Time), cmp.Compare(a.GetUID(), b.GetUID()))
	})

	for _, item := range items {
		owner := client.ObjectKeyFromObject(item)

		switch status := item.Managed(); {
		case status.PendingCreate != nil:
			r.claims.hold(owner, keyClaim(status.PendingCreate.Key))
		case owns(item):
			r.claims.hold(owner, idClaim(status.ExternalID))
		}
	}

	r.seeded = true

	return nil
}

func (r *Reconciler[R, O]) list(ctx context.Context, options ...client.ListOption) ([]R, error) {
	list := r.NewList()
	if err := r.client.List(ctx, list, options...); err != nil {
		return nil, fmt.Errorf("list the resources of the kind %s: %w", r.kind, err)
	}

	objects, err := meta.ExtractList(list)
	if err != nil {
		return nil, err
	}

	items := make([]R, 0, len(objects))

	for _, object := range objects {
		if item, ok := object.(R); ok {
			items = append(items, item)
		}
	}

	return items, nil
}

// errUnchanged ends a pass that found nothing to check yet, so the status stays as it is.
var errUnchanged = errors.New("nothing to check yet")

func (p *pass[R, O]) run(ctx context.Context) error {
	if !p.resource.GetDeletionTimestamp().IsZero() {
		return p.delete(ctx)
	}

	if !controllerutil.ContainsFinalizer(p.resource, v1alpha1.Finalizer) {
		controllerutil.AddFinalizer(p.resource, v1alpha1.Finalizer)

		if err := p.patchMetadata(ctx); err != nil {
			return fmt.Errorf("add the finalizer: %w", err)
		}
	}

	references, err := p.resolve(ctx)
	if err != nil {
		return err
	}

	p.parents = references.parents

	// The result of an earlier create has to be known before anything else, also when the resource may
	// not use its references any more. The search only reads.
	if p.resource.Managed().PendingCreate != nil {
		if err := p.recover(ctx, references.missing); err != nil {
			return err
		}
	}

	if references.problem != nil {
		return references.problem
	}

	if observeOnly(p.resource) {
		return p.observe(ctx)
	}

	return p.manage(ctx)
}

// manage creates, adopts, or updates the object of a resource with the policy Full.
func (p *pass[R, O]) manage(ctx context.Context) error {
	status := p.resource.Managed()
	named := p.resource.Management().ExternalID

	switch {
	case !owns(p.resource) && (named != "" || status.ExternalID != ""):
		return p.adopt(ctx)
	case !owns(p.resource):
		return p.create(ctx)
	case named != "" && named != status.ExternalID:
		return stop(0, v1alpha1.ReasonOwnershipConflict,
			"The resource owns the object %s, so it cannot take over the object of spec.externalID.", status.ExternalID)
	}

	if !p.claims.hold(p.owner, idClaim(status.ExternalID)) {
		return p.conflict()
	}

	object, at, err := p.check(ctx)
	if err != nil {
		return err
	}

	return p.sync(ctx, object, at)
}

func (p *pass[R, O]) conflict() error {
	return stop(localRetry, v1alpha1.ReasonOwnershipConflict, "Another %s manages the same Buildkite object.", p.kind)
}

// adopt takes over the object that the spec names.
func (p *pass[R, O]) adopt(ctx context.Context) error {
	named := p.resource.Management().ExternalID
	if named == "" {
		return stop(localRetry, v1alpha1.ReasonAlreadyExists,
			"The resource observes an object that it does not own. Set spec.externalID to take it over.")
	}

	if !p.settings.Adoption.Allows(p.resource.GetNamespace(), named) {
		return stop(localRetry, v1alpha1.ReasonAdoptionNotAllowed,
			"The install settings do not allow this namespace to adopt the object of spec.externalID.")
	}

	if !p.claims.hold(p.owner, idClaim(named)) {
		return p.conflict()
	}

	at := p.Clock.Now()

	object, err := p.read(ctx, buildkite.ClassChange, named)
	if err != nil {
		return err
	}

	p.connect(object, v1alpha1.OwnershipAdopted)

	if err := p.save(ctx); err != nil {
		return err
	}

	p.event(corev1.EventTypeNormal, "Adopted", "Adopt", "Took over the Buildkite object %s.", named)

	return p.sync(ctx, object, at)
}

// observe compares an object with the spec, and never writes to Buildkite.
func (p *pass[R, O]) observe(ctx context.Context) error {
	status := p.resource.Managed()
	named := p.resource.Management().ExternalID

	if owns(p.resource) {
		status.Ownership = v1alpha1.OwnershipObserved
		p.settled = false

		// The status loses the ownership first, so that no other resource owns the object meanwhile.
		if err := p.save(ctx); err != nil {
			return err
		}
	}

	p.claims.release(p.owner)

	if named != "" && status.ExternalID != named {
		p.disconnect()
	}

	if status.ExternalID != "" {
		object, at, err := p.check(ctx)
		if err != nil {
			return err
		}

		return p.report(object, at)
	}

	if !p.settings.Observe.Allows(p.resource.GetNamespace()) {
		return stop(localRetry, v1alpha1.ReasonObserveNotAllowed,
			"The install settings do not allow this namespace to observe an existing object.")
	}

	at := p.Clock.Now()

	object, err := p.lookUp(ctx, named)
	if err != nil {
		return err
	}

	p.connect(object, v1alpha1.OwnershipObserved)

	return p.report(object, at)
}

// lookUp reads the object with the ID, or the one object with the key of the resource.
func (p *pass[R, O]) lookUp(ctx context.Context, named string) (O, error) {
	var none O

	if named != "" {
		return p.read(ctx, buildkite.ClassChange, named)
	}

	key := p.adapter.Key(p.resource)

	objects, err := p.adapter.Find(buildkite.WithClass(ctx, buildkite.ClassChange), p.declared(), key)
	if err != nil {
		return none, remote(err)
	}

	switch len(objects) {
	case 0:
		return none, stop(0, v1alpha1.ReasonExternalObjectMissing, "Buildkite has no object with the key %q.", key)
	case 1:
		return objects[0], nil
	default:
		return none, stop(0, v1alpha1.ReasonAlreadyExists,
			"Buildkite has %d objects with the key %q. Set spec.externalID to name one.", len(objects), key)
	}
}

// report writes the differences of an observe-only resource into its status.
func (p *pass[R, O]) report(object O, at time.Time) error {
	status := p.resource.Managed()
	status.LastDriftCheck = stamp(at)
	status.Differences = p.adapter.Compare(p.declared(), object)
	p.adapter.Record(p.resource, object)

	if len(status.Differences) > 0 {
		return stop(0, v1alpha1.ReasonDriftDetected, "These fields differ from Buildkite: %s.", fields(status.Differences))
	}

	return nil
}

// check returns the current object and the time of the read. A pass that is only a drift check uses the
// snapshot, and it reads the object on its own only if the snapshot shows a problem.
func (p *pass[R, O]) check(ctx context.Context) (O, time.Time, error) {
	var none O

	status := p.resource.Managed()
	class := buildkite.ClassChange

	if p.settled {
		class = buildkite.ClassDrift
		now := p.Clock.Now()
		last := status.LastDriftCheck.Time

		reading, known := buildkite.Reading[O]{}, false
		if p.Snapshot != nil {
			reading, known = p.Snapshot.Lookup(status.ExternalID, p.lastWrite(status.ExternalID))
		}

		switch {
		// The status has whole seconds, so a reading of the same second can still be news.
		case known && !reading.At.Truncate(time.Second).Before(last):
			if reading.Found && len(p.adapter.Compare(p.declared(), reading.Object)) == 0 {
				return reading.Object, reading.At, nil
			}
		case now.Before(last.Add(p.interval())):
			return none, now, errUnchanged
		case p.Snapshot != nil && now.Before(later(last, p.started).Add(p.interval()*3/2)):
			// The snapshot is late, for example after a restart. A read for each object now would use the
			// allowance that the snapshot needs.
			return none, now, errUnchanged
		}
	}

	at := p.Clock.Now()

	object, err := p.read(ctx, class, status.ExternalID)

	return object, at, err
}

// read reads one object by its ID.
func (p *pass[R, O]) read(ctx context.Context, class buildkite.Class, externalID string) (O, error) {
	at := p.Clock.Now()

	object, err := p.adapter.Get(buildkite.WithClass(ctx, class), p.declared(), externalID)
	if !buildkite.IsNotFound(err) {
		return object, remote(err)
	}

	if p.resource.Managed().ExternalID == externalID {
		p.resource.Managed().LastDriftCheck = stamp(at)
		p.resource.Managed().Differences = nil
	}

	return object, stop(0, v1alpha1.ReasonExternalObjectMissing,
		"Buildkite has no object with the ID %s, or the token cannot see it. The operator does not create it again.",
		externalID)
}

// sync updates the object where it differs from the spec.
func (p *pass[R, O]) sync(ctx context.Context, object O, at time.Time) error {
	status := p.resource.Managed()
	status.Differences = nil
	status.LastDriftCheck = stamp(at)

	p.adapter.Record(p.resource, object)

	differences := p.adapter.Compare(p.declared(), object)
	if len(differences) == 0 {
		return nil
	}

	class := buildkite.ClassChange
	if p.settled {
		class = buildkite.ClassDrift
	}

	updated, err := p.adapter.Update(buildkite.WithClass(ctx, class), p.declared(), object, differences)
	p.wrote(status.ExternalID)

	if err != nil {
		return remote(err)
	}

	if p.settled {
		p.event(corev1.EventTypeNormal, "DriftCorrected", "Update",
			"Restored these fields, which changed in Buildkite: %s.", fields(differences))
	} else {
		p.event(corev1.EventTypeNormal, "Updated", "Update", "Changed these fields: %s.", fields(differences))
	}

	p.adapter.Record(p.resource, updated)

	if left := p.adapter.Compare(p.declared(), updated); len(left) > 0 {
		// Buildkite changes some values, or ignores them. Another update would have the same result.
		return stop(0, v1alpha1.ReasonRequestRefused,
			"Buildkite accepted the update, but these fields still differ: %s.", fields(left))
	}

	return nil
}

// finish writes the conditions, and says when the next pass is due.
func (p *pass[R, O]) finish(ctx context.Context, err error) (ctrl.Result, error) {
	if errors.Is(err, errGone) {
		return ctrl.Result{}, nil
	}

	if errors.Is(err, errUnchanged) {
		return ctrl.Result{RequeueAfter: p.next()}, p.saveIfChanged(ctx)
	}

	if err == nil {
		p.condition(v1alpha1.ConditionReady, metav1.ConditionTrue, v1alpha1.ReasonAvailable, "The object exists in Buildkite.")
		p.condition(v1alpha1.ConditionSynced, metav1.ConditionTrue, v1alpha1.ReasonInSync, "The object matches the spec.")
		p.resource.Managed().ObservedGeneration = p.resource.GetGeneration()

		return ctrl.Result{RequeueAfter: p.next()}, p.saveIfChanged(ctx)
	}

	state, backOff := explain(err)
	if state == nil {
		return ctrl.Result{}, err
	}

	temporary := state.reason == v1alpha1.ReasonRateLimited || state.reason == v1alpha1.ReasonRequestFailed

	// A drift check that could not run says nothing about the object.
	if !p.settled || !temporary {
		p.stop(state)
	}

	if err := p.saveIfChanged(ctx); err != nil {
		return ctrl.Result{}, err
	}

	if backOff {
		return ctrl.Result{}, err
	}

	if state.retry == 0 {
		return ctrl.Result{RequeueAfter: p.next()}, nil
	}

	return ctrl.Result{RequeueAfter: spread(state.retry)}, nil
}

// stop writes the reason into the conditions, and records an event if the reason is new.
func (p *pass[R, O]) stop(state *stopped) {
	status := p.resource.Managed()
	before := meta.FindStatusCondition(status.Conditions, v1alpha1.ConditionSynced)

	if before == nil || before.Reason != state.reason {
		p.event(corev1.EventTypeWarning, state.reason, "Reconcile", "%s", state.message)
	}

	p.condition(v1alpha1.ConditionSynced, metav1.ConditionFalse, state.reason, state.message)

	switch {
	case status.ExternalID == "" || state.reason == v1alpha1.ReasonExternalObjectMissing:
		p.condition(v1alpha1.ConditionReady, metav1.ConditionFalse, state.reason, state.message)
	case state.reason == v1alpha1.ReasonDriftDetected:
		p.condition(v1alpha1.ConditionReady, metav1.ConditionTrue, v1alpha1.ReasonAvailable, "The object exists in Buildkite.")
	case meta.FindStatusCondition(status.Conditions, v1alpha1.ConditionReady) == nil:
		p.condition(v1alpha1.ConditionReady, metav1.ConditionUnknown, state.reason, state.message)
	}

	status.ObservedGeneration = p.resource.GetGeneration()
}

func (p *pass[R, O]) condition(name string, value metav1.ConditionStatus, reason, message string) {
	const longest = 32768

	if len(message) > longest {
		message = message[:longest]
	}

	meta.SetStatusCondition(&p.resource.Managed().Conditions, metav1.Condition{
		Type: name, Status: value, Reason: reason, Message: message,
		ObservedGeneration: p.resource.GetGeneration(),
		LastTransitionTime: metav1.NewTime(p.Clock.Now()),
	})
}

// next returns the wait until the next drift check.
func (p *pass[R, O]) next() time.Duration {
	last := p.resource.Managed().LastDriftCheck
	if last == nil {
		return spread(p.interval())
	}

	return spread(max(last.Add(p.interval()).Sub(p.Clock.Now()), localRetry))
}

func (p *pass[R, O]) interval() time.Duration { return p.settings.Drift.Interval.Duration }

// connect records which object belongs to the resource.
func (p *pass[R, O]) connect(object O, ownership v1alpha1.Ownership) {
	identity := p.adapter.Identify(object)
	status := p.resource.Managed()
	status.ExternalID = identity.ExternalID
	status.GraphQLID = identity.GraphQLID
	status.Ownership = ownership
	status.PendingCreate = nil

	p.adapter.Record(p.resource, object)
}

// disconnect removes what the status says about an object.
func (p *pass[R, O]) disconnect() {
	status := p.resource.Managed()
	status.ExternalID = ""
	status.GraphQLID = ""
	status.Ownership = ""
	status.LastDriftCheck = nil
	status.Differences = nil
}

func (p *pass[R, O]) declared() Declared[R] {
	return Declared[R]{Resource: p.resource, Parents: p.parents}
}

func (p *pass[R, O]) saveIfChanged(ctx context.Context) error {
	if equality.Semantic.DeepEqual(p.saved, p.resource) {
		return nil
	}

	return p.save(ctx)
}

// save writes the status. The write fails if the pass has an old copy of the resource.
func (p *pass[R, O]) save(ctx context.Context) error {
	if err := p.client.Status().Update(ctx, p.resource); err != nil {
		return fmt.Errorf("write the status: %w", err)
	}

	p.saved = clone(p.resource)

	return nil
}

// patchMetadata writes the finalizers. The write fails if the pass has an old copy of the resource.
func (p *pass[R, O]) patchMetadata(ctx context.Context) error {
	patch := client.MergeFromWithOptions(p.saved, client.MergeFromWithOptimisticLock{})
	if err := p.client.Patch(ctx, p.resource, patch); err != nil {
		return err
	}

	p.saved = clone(p.resource)

	return nil
}

func (p *pass[R, O]) event(level, reason, action, format string, args ...any) {
	// An event has a limit of 1024 bytes for its note, and the API server refuses a longer one.
	const longest = 1024

	note := []rune(fmt.Sprintf(format, args...))
	for len(string(note)) > longest {
		note = note[:len(note)-1]
	}

	p.Events.Eventf(p.resource, nil, level, reason, action, "%s", string(note))
}

func (r *Reconciler[R, O]) wrote(externalID string) { r.writes.Store(externalID, r.Clock.Now()) }

func (r *Reconciler[R, O]) lastWrite(externalID string) time.Time {
	at, ok := r.writes.Load(externalID)
	if !ok {
		return time.Time{}
	}

	return at.(time.Time) //nolint:forcetypeassert // wrote stores only this type
}

// owns says if the operator may change the object of the resource.
func owns(resource Resource) bool {
	status := resource.Managed()

	return status.ExternalID != "" &&
		(status.Ownership == v1alpha1.OwnershipCreated || status.Ownership == v1alpha1.OwnershipAdopted)
}

// settled says if the last pass compared this spec with the object, so that only a change in Buildkite
// can make a difference.
func settled(resource Resource) bool {
	status := resource.Managed()
	synced := meta.FindStatusCondition(status.Conditions, v1alpha1.ConditionSynced)

	if synced == nil || status.LastDriftCheck == nil || status.ObservedGeneration != resource.GetGeneration() {
		return false
	}

	switch synced.Reason {
	case v1alpha1.ReasonInSync, v1alpha1.ReasonDriftDetected, v1alpha1.ReasonExternalObjectMissing:
		return true
	default:
		return false
	}
}

// stamp returns a time as the API server stores it, in whole seconds.
func stamp(at time.Time) *metav1.Time { return &metav1.Time{Time: at.Truncate(time.Second)} }

func fields(differences []v1alpha1.Difference) string {
	text := ""

	for i, difference := range differences {
		if i > 0 {
			text += ", "
		}

		text += difference.Field
	}

	return text
}

func clone[R Resource](resource R) R {
	return resource.DeepCopyObject().(R) //nolint:forcetypeassert // a deep copy has the type of its original
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

// spread adds up to a tenth to a wait, so that resources that started together drift apart.
func spread(wait time.Duration) time.Duration {
	return wait + rand.N(wait/10+1) //nolint:gosec // the wait is no secret
}

func asStopped(err error) (*stopped, bool) { return errors.AsType[*stopped](err) }
