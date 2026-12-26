// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	testclock "k8s.io/utils/clock/testing"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/ledger"
	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

// queue is a namespaced kind of these tests. It refers to a Cluster, which has to consent, and to
// another queue of its namespace.
type queue struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`

	Spec   queueSpec              `json:"spec"`
	Status v1alpha1.ManagedStatus `json:"status"`
}

type queueSpec struct {
	v1alpha1.ManagementSpec `json:",inline"`

	DeletionPolicy v1alpha1.DeletionPolicy `json:"deletionPolicy"`
	Name           string                  `json:"name"`
	Text           *string                 `json:"text,omitempty"`
	ClusterRef     string                  `json:"clusterRef"`
	ClusterID      string                  `json:"clusterID"`
	ParentRef      string                  `json:"parentRef"`
}

type queueList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata"`

	Items []queue `json:"items"`
}

func (q *queue) Management() *v1alpha1.ManagementSpec { return &q.Spec.ManagementSpec }
func (q *queue) Managed() *v1alpha1.ManagedStatus     { return &q.Status }
func (q *queue) OnDelete() v1alpha1.DeletionPolicy    { return q.Spec.DeletionPolicy }

func (q *queue) DeepCopyObject() runtime.Object {
	result := &queue{TypeMeta: q.TypeMeta, Spec: q.Spec}
	q.DeepCopyInto(&result.ObjectMeta)
	q.Status.DeepCopyInto(&result.Status)

	return result
}

func (l *queueList) DeepCopyObject() runtime.Object {
	result := &queueList{TypeMeta: l.TypeMeta, ListMeta: l.ListMeta}
	for i := range l.Items {
		result.Items = append(result.Items, *l.Items[i].DeepCopyObject().(*queue))
	}

	return result
}

// thing is an object of the Buildkite of these tests.
type thing struct {
	id, key, text, parent string
	created               time.Time
}

// store is a Buildkite in memory.
type store struct {
	clock  *testclock.FakePassiveClock
	things []thing
	next   int

	reads, writes []string
	// refuse, if set, decides the error of a request before its effect, and lose after it.
	refuse, lose func(request string) error
	// ignores is true if an update changes nothing, as for a value that Buildkite does not accept.
	ignores bool
}

func (s *store) begin(request string, write bool) error {
	if write {
		s.writes = append(s.writes, request)
	} else {
		s.reads = append(s.reads, request)
	}

	if s.refuse != nil {
		return s.refuse(request)
	}

	return nil
}

func (s *store) end(request string) error {
	if s.lose != nil {
		return s.lose(request)
	}

	return nil
}

func (s *store) add(key, text string) string {
	s.next++
	id := fmt.Sprintf("00000000-0000-0000-0000-%012d", s.next)
	s.things = append(s.things, thing{id: id, key: key, text: text, created: s.clock.Now()})

	return id
}

func (s *store) find(id string) *thing {
	for i := range s.things {
		if s.things[i].id == id {
			return &s.things[i]
		}
	}

	return nil
}

var (
	errLost     = errors.New("the connection closed")
	errNotFound = &buildkite.APIError{Status: http.StatusNotFound, Message: "Not Found"}
	errRefused  = &buildkite.APIError{Status: http.StatusForbidden, Message: "the scope write_queues is missing"}
)

// adapter connects a kind of these tests to the store.
type adapter[R Resource] struct {
	*store

	// readOnly makes each write a failure of the test.
	readOnly   *testing.T
	key        func(R) string
	text       func(R) *string
	references func(R) []Reference
}

func (a adapter[R]) write(request string) error {
	if a.readOnly != nil {
		a.readOnly.Errorf("an observe-only resource sent the write %q", request)
	}

	return a.begin(request, true)
}

func (a adapter[R]) References(resource R) []Reference { return a.references(resource) }
func (a adapter[R]) Key(resource R) string             { return a.key(resource) }
func (a adapter[R]) Record(R, thing)                   {}

func (a adapter[R]) Identify(object thing) Identity {
	return Identity{ExternalID: object.id, GraphQLID: "graphql-" + object.id, CreatedAt: object.created}
}

func (a adapter[R]) Compare(declared Declared[R], object thing) []v1alpha1.Difference {
	text := a.text(declared.Resource)
	if text == nil || *text == object.text {
		return nil
	}

	return []v1alpha1.Difference{{Field: "text", Declared: *text, Actual: object.text}}
}

func (a adapter[R]) Get(_ context.Context, _ Declared[R], id string) (thing, error) {
	if err := a.begin("get "+id, false); err != nil {
		return thing{}, err
	}

	if found := a.find(id); found != nil {
		return *found, nil
	}

	return thing{}, errNotFound
}

func (a adapter[R]) Find(_ context.Context, _ Declared[R], key string) ([]thing, error) {
	if err := a.begin("find "+key, false); err != nil {
		return nil, err
	}

	var found []thing

	for _, object := range a.things {
		if object.key == key {
			found = append(found, object)
		}
	}

	return found, nil
}

func (a adapter[R]) Create(_ context.Context, declared Declared[R]) (thing, error) {
	request := "create " + a.key(declared.Resource)
	if err := a.write(request); err != nil {
		return thing{}, err
	}

	text := ""
	if value := a.text(declared.Resource); value != nil {
		text = *value
	}

	created := a.find(a.add(a.key(declared.Resource), text))
	created.parent = declared.Parents["clusterRef"]

	return *created, a.end(request)
}

func (a adapter[R]) Update(_ context.Context, declared Declared[R], object thing, _ []v1alpha1.Difference) (thing, error) {
	request := "update " + object.id
	if err := a.write(request); err != nil {
		return thing{}, err
	}

	found := a.find(object.id)
	if !a.ignores {
		found.text = *a.text(declared.Resource)
	}

	return *found, a.end(request)
}

func (a adapter[R]) Delete(_ context.Context, _ Declared[R], id string) error {
	request := "delete " + id
	if err := a.write(request); err != nil {
		return err
	}

	for i := range a.things {
		if a.things[i].id == id {
			a.things = append(a.things[:i], a.things[i+1:]...)

			return a.end(request)
		}
	}

	return errNotFound
}

// snapshots is a batched read that a test fills.
type snapshots struct {
	readings map[string]buildkite.Reading[thing]
}

func (s *snapshots) Lookup(id string, since time.Time) (buildkite.Reading[thing], bool) {
	reading, ok := s.readings[id]

	return reading, ok && reading.At.After(since)
}

// uncached answers a read of a definition, which the fake cluster does not know.
type uncached struct {
	client.Reader

	definition *metav1.PartialObjectMetadata
	err        error
}

func (u *uncached) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	record, ok := object.(*metav1.PartialObjectMetadata)
	if !ok {
		return u.Reader.Get(ctx, key, object, options...)
	}

	if u.err != nil {
		return u.err
	}

	if u.definition == nil {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "customresourcedefinitions"}, key.Name)
	}

	u.definition.DeepCopyInto(record)

	return nil
}

// harness is an operator with two kinds, a cluster in memory, and a Buildkite in memory.
type harness struct {
	*testing.T

	clock    *testclock.FakePassiveClock
	cluster  client.WithWatch
	uncached *uncached
	settings settings.Settings
	events   *events.FakeRecorder
	// failStatus, if set, decides the error of a write to a status.
	failStatus func(client.Object) error

	queues, clusters store
	snapshot         *snapshots

	queueKind   *Reconciler[*queue, thing]
	clusterKind *Reconciler[*v1alpha1.Cluster, thing]
}

const (
	namespace = "payments"
	other     = "search"
	interval  = time.Hour
)

func newHarness(t *testing.T) *harness {
	t.Helper()

	h := &harness{T: t, clock: testclock.NewFakePassiveClock(time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC))}
	h.settings.Drift.Interval.Duration = interval
	h.settings.Deletion.MaxPerHour = 50
	h.queues.clock, h.clusters.clock = h.clock, h.clock

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, v1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}

	scheme.AddKnownTypeWithName(v1alpha1.GroupVersion.WithKind("Queue"), &queue{})
	scheme.AddKnownTypeWithName(v1alpha1.GroupVersion.WithKind("QueueList"), &queueList{})

	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(v1alpha1.GroupVersion.WithKind("Queue"), meta.RESTScopeNamespace)
	mapper.Add(v1alpha1.GroupVersion.WithKind("Cluster"), meta.RESTScopeRoot)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Namespace"), meta.RESTScopeRoot)
	mapper.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)

	noReferences := func(*v1alpha1.Cluster) []Reference { return nil }

	h.cluster = fake.NewClientBuilder().WithScheme(scheme).WithRESTMapper(mapper).
		WithStatusSubresource(&queue{}, &v1alpha1.Cluster{}).
		WithIndex(&queue{}, referenceIndex, indexReferences(scheme, queueReferences)).
		WithIndex(&v1alpha1.Cluster{}, referenceIndex, indexReferences(scheme, noReferences)).
		WithObjects(
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"team": namespace}}},
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: other, Labels: map[string]string{"team": other}}},
		).
		WithInterceptorFuncs(interceptor.Funcs{SubResourceUpdate: func(
			ctx context.Context, inner client.Client, name string, object client.Object, options ...client.SubResourceUpdateOption,
		) error {
			if h.failStatus != nil {
				if err := h.failStatus(object); err != nil {
					return err
				}
			}

			return inner.SubResource(name).Update(ctx, object, options...)
		}}).
		Build()
	h.uncached = &uncached{Reader: h.cluster, definition: &metav1.PartialObjectMetadata{}}
	h.restart()

	return h
}

func queueReferences(q *queue) []Reference {
	var references []Reference

	if q.Spec.ClusterRef != "" || q.Spec.ClusterID != "" {
		references = append(references, Reference{
			Field: "clusterRef", Target: &v1alpha1.Cluster{}, Name: q.Spec.ClusterRef, RawID: q.Spec.ClusterID,
		})
	}

	if q.Spec.ParentRef != "" {
		references = append(references, Reference{
			Field: "parentRef", Target: &queue{}, Namespace: q.Namespace, Name: q.Spec.ParentRef,
		})
	}

	return references
}

// restart replaces everything that the operator keeps in memory.
func (h *harness) restart() {
	h.Helper()

	h.events = events.NewFakeRecorder(1000)
	h.snapshot = &snapshots{readings: map[string]buildkite.Reading[thing]{}}

	shell := &Shell{
		Client: h.cluster, Uncached: h.uncached, Events: h.events, Clock: h.clock,
		Settings:  func() (settings.Settings, error) { return h.settings, nil },
		Deletions: ledger.NewDeletions(h.cluster, "bk-operator", h.clock),
	}

	queues := adapter[*queue]{
		store: &h.queues, references: queueReferences,
		key:  func(q *queue) string { return q.Spec.Name },
		text: func(q *queue) *string { return q.Spec.Text },
	}
	clusters := adapter[*v1alpha1.Cluster]{
		store: &h.clusters, references: func(*v1alpha1.Cluster) []Reference { return nil },
		key:  func(c *v1alpha1.Cluster) string { return c.Spec.Name },
		text: func(c *v1alpha1.Cluster) *string { return c.Spec.Description },
	}
	observedQueues, observedClusters := queues, clusters
	observedQueues.readOnly, observedClusters.readOnly = h.T, h.T

	var err error

	h.queueKind, err = New(shell, Kind[*queue, thing]{
		New: func() *queue { return &queue{} }, NewList: func() client.ObjectList { return &queueList{} },
		Full: queues, ReadOnly: observedQueues, Snapshot: h.snapshot,
	})
	if err != nil {
		h.Fatal(err)
	}

	h.clusterKind, err = New(shell, Kind[*v1alpha1.Cluster, thing]{
		New:     func() *v1alpha1.Cluster { return &v1alpha1.Cluster{} },
		NewList: func() client.ObjectList { return &v1alpha1.ClusterList{} },
		Full:    clusters, ReadOnly: observedClusters,
	})
	if err != nil {
		h.Fatal(err)
	}

	date := func(ctx context.Context) (context.Context, func() time.Time) {
		return ctx, func() time.Time { return h.clock.Now().Truncate(time.Second) }
	}
	h.queueKind.captureDate, h.clusterKind.captureDate = date, date
}

func (h *harness) advance(wait time.Duration) { h.clock.SetTime(h.clock.Now().Add(wait)) }

// apply writes a resource, and raises its generation as the API server does.
func (h *harness) apply(object client.Object) {
	h.Helper()

	object.SetGeneration(object.GetGeneration() + 1)

	var err error
	if object.GetResourceVersion() == "" {
		object.SetUID(types.UID("uid-" + object.GetName()))
		err = h.cluster.Create(h.Context(), object)
	} else {
		err = h.cluster.Update(h.Context(), object)
	}

	if err != nil {
		h.Fatal(err)
	}
}

// queue returns the queue as the cluster has it.
func (h *harness) queue(name string) *queue {
	h.Helper()

	result := &queue{}
	if err := h.cluster.Get(h.Context(), client.ObjectKey{Namespace: namespace, Name: name}, result); err != nil {
		h.Fatal(err)
	}

	return result
}

// edit changes a queue of the namespace.
func (h *harness) edit(name string, change func(*queue)) {
	h.Helper()

	object := h.queue(name)
	change(object)
	h.apply(object)
}

func (h *harness) remove(object client.Object) {
	h.Helper()

	if err := h.cluster.Delete(h.Context(), object); err != nil {
		h.Fatal(err)
	}
}

// gone says if the queue has no finalizer any more, so that Kubernetes removed it.
func (h *harness) gone(name string) bool {
	h.Helper()

	err := h.cluster.Get(h.Context(), client.ObjectKey{Namespace: namespace, Name: name}, &queue{})

	return apierrors.IsNotFound(err)
}

// reconcile runs one pass for a queue of the namespace.
func (h *harness) reconcile(name string) (ctrl.Result, error) {
	return h.queueKind.Reconcile(h.Context(), request(name))
}

func request(name string) ctrl.Request {
	return ctrl.Request{NamespacedName: client.ObjectKey{Namespace: namespace, Name: name}}
}

func contextWithTimeout(t *testing.T, wait time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()

	return context.WithTimeout(t.Context(), wait)
}

// brokenReader fails each read.
type brokenReader struct{ err error }

func (b brokenReader) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return b.err
}

func (b brokenReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return b.err
}

// settle runs a pass for a queue that must not fail.
func (h *harness) settle(name string) ctrl.Result {
	h.Helper()

	result, err := h.reconcile(name)
	if err != nil {
		h.Fatalf("reconcile %s: %v", name, err)
	}

	return result
}

func (h *harness) settleCluster(name string) {
	h.Helper()

	if _, err := h.clusterKind.Reconcile(h.Context(), ctrl.Request{NamespacedName: client.ObjectKey{Name: name}}); err != nil {
		h.Fatalf("reconcile the cluster %s: %v", name, err)
	}
}

// expect checks the conditions of a queue.
func (h *harness) expect(name string, ready, synced metav1.ConditionStatus, reason string) {
	h.Helper()

	conditions := h.queue(name).Status.Conditions
	for kind, want := range map[string]metav1.ConditionStatus{
		v1alpha1.ConditionReady: ready, v1alpha1.ConditionSynced: synced,
	} {
		got := meta.FindStatusCondition(conditions, kind)
		if got == nil || got.Status != want {
			h.Errorf("%s of %s is %+v, want %s", kind, name, got, want)
		}
	}

	if got := meta.FindStatusCondition(conditions, v1alpha1.ConditionSynced); got == nil || got.Reason != reason {
		h.Errorf("the reason of %s is %+v, want %s", name, got, reason)
	}
}

func (h *harness) expectWrites(want ...string) {
	h.Helper()

	if !slices.Equal(h.queues.writes, want) {
		h.Errorf("the writes are %q, want %q", h.queues.writes, want)
	}
}

func newQueue(name string, changes ...func(*queue)) *queue {
	result := &queue{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: queueSpec{
			ManagementSpec: v1alpha1.ManagementSpec{ManagementPolicy: v1alpha1.ManagementFull},
			DeletionPolicy: v1alpha1.DeletionDelete, Name: name, Text: ptr.To("declared"),
		},
	}
	for _, change := range changes {
		change(result)
	}

	return result
}

func observing(q *queue) { q.Spec.ManagementPolicy = v1alpha1.ManagementObserveOnly }

func naming(id string) func(*queue) { return func(q *queue) { q.Spec.ExternalID = id } }
