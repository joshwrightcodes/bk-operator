//go:build integration

// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/operator"
	"github.com/joshwrightcodes/bk-operator/internal/telemetry"
	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

// install is an operator with its own namespace and its own Buildkite.
type install struct {
	*testing.T

	namespace string
	settings  string
	buildkite *fakebuildkite.Server
	client    client.Client
}

func newInstall(t *testing.T) *install {
	t.Helper()

	kubernetes, err := client.New(cluster, client.Options{Scheme: operator.Scheme()})
	if err != nil {
		t.Fatal(err)
	}

	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "install-"}}
	if err := kubernetes.Create(t.Context(), namespace); err != nil {
		t.Fatal(err)
	}

	i := &install{
		T: t, namespace: namespace.Name, client: kubernetes,
		settings:  filepath.Join(t.TempDir(), "settings.yaml"),
		buildkite: fakebuildkite.New(t, fakebuildkite.Options{Limits: fakebuildkite.Unlimited()}),
	}
	i.configure(fakebuildkite.DefaultOrganization, "")

	return i
}

// configure writes the settings file. The text holds more settings as YAML.
func (i *install) configure(organization, text string) {
	i.Helper()

	settings := fmt.Sprintf("organization: %s\napi:\n  restURL: %s\n  graphqlURL: %s\n%s",
		organization, i.buildkite.URL, i.buildkite.GraphQLURL, text)
	if err := os.WriteFile(i.settings, []byte(settings), 0o600); err != nil {
		i.Fatal(err)
	}
}

// running is one process of the operator.
type running struct {
	*install

	health string
	output *lockedBuffer
	cancel context.CancelFunc
	done   chan error
}

func (i *install) start() *running {
	i.Helper()

	ctx, cancel := context.WithCancel(i.Context())
	r := &running{install: i, health: freeAddress(i.T), output: &lockedBuffer{}, cancel: cancel, done: make(chan error, 1)}

	export, err := telemetry.Start(ctx, telemetry.Options{Version: "test", Output: r.output, Getenv: os.Getenv})
	if err != nil {
		i.Fatal(err)
	}

	go func() {
		err := i.run(ctx, r.health, export.Logger)

		if stopped := export.Stop(context.WithoutCancel(ctx)); err == nil {
			err = stopped
		}

		r.done <- err
	}()

	i.Cleanup(r.cancel)

	return r
}

func (i *install) run(ctx context.Context, health string, logger logr.Logger) error {
	return operator.Run(ctx, cluster, operator.Options{
		HealthAddress: health, LeaderElection: true, Namespace: i.namespace,
		SettingsFile: i.settings, TokenFile: i.buildkite.TokenFile, Logger: logger,
	})
}

// stop ends the operator, as Kubernetes does with a pod.
func (r *running) stop() {
	r.Helper()
	r.cancel()

	select {
	case err := <-r.done:
		if err != nil {
			r.Fatalf("the operator stopped with an error: %v\n%s", err, r.output.String())
		}
	case <-time.After(patience):
		r.Fatalf("the operator did not stop\n%s", r.output.String())
	}
}

func (i *install) get(name string) (*v1alpha1.Cluster, bool) {
	i.Helper()

	result := &v1alpha1.Cluster{}

	err := i.client.Get(i.Context(), client.ObjectKey{Name: name}, result)
	if client.IgnoreNotFound(err) != nil {
		i.Fatal(err)
	}

	return result, err == nil
}

func (i *install) create(name string, spec v1alpha1.ClusterSpec) {
	i.Helper()

	resource := &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: spec}
	if err := i.client.Create(i.Context(), resource); err != nil {
		i.Fatal(err)
	}

	// A failed test must not leave a resource for the next one.
	i.Cleanup(func() {
		ctx := context.WithoutCancel(i.Context())
		if err := i.client.Get(ctx, client.ObjectKeyFromObject(resource), resource); err != nil {
			return
		}

		resource.Finalizers = nil
		_ = i.client.Update(ctx, resource)
		_ = i.client.Delete(ctx, resource)
	})
}

// edit changes a resource, and tries again after a write of the operator.
func (i *install) edit(name string, change func(*v1alpha1.Cluster)) error {
	i.Helper()

	for {
		resource, found := i.get(name)
		if !found {
			i.Fatalf("the cluster %s is gone", name)
		}

		change(resource)

		if err := i.client.Update(i.Context(), resource); !apierrors.IsConflict(err) {
			return err
		}
	}
}

func (i *install) mustEdit(name string, change func(*v1alpha1.Cluster)) {
	i.Helper()

	if err := i.edit(name, change); err != nil {
		i.Fatal(err)
	}
}

func (i *install) remove(name string) {
	i.Helper()

	if err := i.client.Delete(i.Context(), &v1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}}); err != nil {
		i.Fatal(err)
	}
}

// waitFor waits until the condition Synced has the reason for the current spec.
func (i *install) waitFor(name, reason string) *v1alpha1.Cluster {
	i.Helper()

	var resource *v1alpha1.Cluster

	eventually(i.T, name+" to report "+reason, func() bool {
		resource, _ = i.get(name)
		synced := meta.FindStatusCondition(resource.Status.Conditions, v1alpha1.ConditionSynced)

		return synced != nil && synced.Reason == reason && synced.ObservedGeneration == resource.Generation
	})

	return resource
}

func (i *install) waitUntilGone(name string) {
	i.Helper()
	eventually(i.T, name+" to be gone", func() bool {
		_, found := i.get(name)

		return !found
	})
}
