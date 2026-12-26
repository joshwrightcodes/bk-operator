//go:build integration

// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package integration runs the operator against a real API server and etcd, which envtest starts.
package integration

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
)

// patience is how long a test waits for the operator to reach a state.
const patience = 30 * time.Second

// definitions is the directory of the custom resource definitions.
const definitions = "../../deploy/helm/bk-operator-crds/templates"

// cluster is the API server that every test uses.
var cluster *rest.Config

func TestMain(m *testing.M) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Fprintln(os.Stderr, "KUBEBUILDER_ASSETS is not set: run mise run integration")
		os.Exit(2)
	}

	// The loggers of controller-runtime and client-go belong to the process, and the command sets them.
	log.SetLogger(logr.Discard())
	klog.SetLogger(logr.Discard())

	environment := &envtest.Environment{CRDDirectoryPaths: []string{definitions}}

	var err error

	cluster, err = environment.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start the API server:", err)
		os.Exit(1)
	}

	status := m.Run()

	if err := environment.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "stop the API server:", err)

		status = 1
	}

	os.Exit(status)
}

func TestTheOperatorBecomesReadyHoldsTheLeaseAndStops(t *testing.T) {
	install := newInstall(t)
	run := install.start()
	health := run.health

	reader, err := client.New(cluster, client.Options{Scheme: operator.Scheme()})
	if err != nil {
		t.Fatal(err)
	}

	var lease coordinationv1.Lease

	key := client.ObjectKey{Namespace: install.namespace, Name: "bk-operator-leader"}
	holder := func() string {
		if err := reader.Get(t.Context(), key, &lease); err != nil || lease.Spec.HolderIdentity == nil {
			return ""
		}

		return *lease.Spec.HolderIdentity
	}

	eventually(t, "the liveness check to pass", func() bool { return answers(t, health, "/healthz") })
	eventually(t, "the readiness check to pass", func() bool { return answers(t, health, "/readyz") })
	eventually(t, "the operator to hold the Lease", func() bool { return holder() != "" })

	run.stop()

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
