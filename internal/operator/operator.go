// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package operator builds the controller manager and runs it. A controller for a kind registers
// itself with the manager here.
package operator

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
)

// leaseName is the Lease that the replicas of one install compete for.
const leaseName = "bk-operator-leader"

// Options configures the manager. The command fills it from its flags.
type Options struct {
	// HealthAddress serves /healthz and /readyz.
	HealthAddress string
	// LeaderElection makes the replicas compete for a Lease.
	LeaderElection bool
	// LeaderElectionNamespace is the namespace of the Lease. Empty means the namespace of the pod.
	LeaderElectionNamespace string
	// Output receives the log, as JSON lines.
	Output io.Writer
}

// Scheme returns the types that the operator reads and writes: the built-in types of Kubernetes and
// the API of this project.
func Scheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(v1alpha1.AddToScheme(scheme))

	return scheme
}

// Run starts the manager on the cluster, and returns when the context ends or the manager fails.
func Run(ctx context.Context, cluster *rest.Config, options Options) error {
	logger := logr.FromSlogHandler(slog.NewJSONHandler(options.Output, nil))
	// controller-runtime and client-go each keep a global logger. Without these, their records are
	// lost or leave in another format.
	log.SetLogger(logger)
	klog.SetLogger(logger)

	manager, err := ctrl.NewManager(cluster, ctrl.Options{
		Scheme:                 Scheme(),
		Logger:                 logger,
		HealthProbeBindAddress: options.HealthAddress,
		// controller-runtime serves Prometheus metrics on :8080 by default. The operator will export
		// its telemetry through OpenTelemetry only, so that endpoint stays off.
		Metrics:                 metricsserver.Options{BindAddress: "0"},
		LeaderElection:          options.LeaderElection,
		LeaderElectionID:        leaseName,
		LeaderElectionNamespace: options.LeaderElectionNamespace,
		// The process ends as soon as the manager stops, so the next replica need not wait for the
		// Lease to expire.
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		return fmt.Errorf("create the manager: %w", err)
	}

	if err := manager.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return fmt.Errorf("add the liveness check: %w", err)
	}

	if err := manager.AddReadyzCheck("ping", healthz.Ping); err != nil {
		return fmt.Errorf("add the readiness check: %w", err)
	}

	if err := manager.Start(ctx); err != nil {
		return fmt.Errorf("run the manager: %w", err)
	}

	return nil
}
