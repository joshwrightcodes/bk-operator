//go:build integration

// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package integration runs the operator against a real API server and etcd, which envtest starts.
package integration

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
)

// patience is how long a test waits for the operator to reach a state.
const patience = 30 * time.Second

func startCluster(t *testing.T) *rest.Config {
	t.Helper()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Fatal("KUBEBUILDER_ASSETS is not set: run mise run integration")
	}

	environment := &envtest.Environment{
		CRDDirectoryPaths: []string{"../../deploy/helm/bk-operator-crds/templates"},
	}

	cluster, err := environment.Start()
	if err != nil {
		t.Fatalf("start the API server: %v", err)
	}

	t.Cleanup(func() {
		if err := environment.Stop(); err != nil {
			t.Errorf("stop the API server: %v", err)
		}
	})

	return cluster
}

func TestTheOperatorBecomesReadyHoldsTheLeaseAndStops(t *testing.T) {
	cluster := startCluster(t)
	health := freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	var output lockedBuffer

	done := make(chan error, 1)

	go func() {
		done <- operator.Run(ctx, cluster, operator.Options{
			HealthAddress:           health,
			LeaderElection:          true,
			LeaderElectionNamespace: "default",
			Output:                  &output,
		})
	}()

	reader, err := client.New(cluster, client.Options{Scheme: operator.Scheme()})
	if err != nil {
		t.Fatal(err)
	}

	var lease coordinationv1.Lease

	key := client.ObjectKey{Namespace: "default", Name: "bk-operator-leader"}
	holder := func() string {
		if err := reader.Get(t.Context(), key, &lease); err != nil || lease.Spec.HolderIdentity == nil {
			return ""
		}

		return *lease.Spec.HolderIdentity
	}

	eventually(t, "the liveness check to pass", func() bool { return answers(t, health, "/healthz") })
	eventually(t, "the readiness check to pass", func() bool { return answers(t, health, "/readyz") })
	eventually(t, "the operator to hold the Lease", func() bool { return holder() != "" })

	stop()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the operator stopped with an error: %v\n%s", err, output.String())
		}
	case <-time.After(patience):
		t.Fatalf("the operator did not stop\n%s", output.String())
	}

	// holder hides a failed read, and here an empty holder means success, so this reads on its own.
	var released coordinationv1.Lease
	if err := reader.Get(t.Context(), key, &released); err != nil {
		t.Fatalf("read the Lease after the stop: %v", err)
	}

	if got := released.Spec.HolderIdentity; got != nil && *got != "" {
		t.Errorf("%q still holds the Lease after a clean stop", *got)
	}
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()

	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if condition() {
			return
		}
	}

	t.Fatalf("waited %s for %s", patience, what)
}

func answers(t *testing.T, address, path string) bool {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+path, nil)
	if err != nil {
		t.Fatal(err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()

	return response.StatusCode == http.StatusOK
}

// freeAddress gives a loopback address whose port was free a moment ago.
func freeAddress(t *testing.T) string {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()

	return listener.Addr().String()
}

// lockedBuffer lets the operator write its log while the test reads it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.String()
}
