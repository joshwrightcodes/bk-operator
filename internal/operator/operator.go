// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Package operator builds the controller manager and runs it. A controller for a kind registers
// itself with the manager here.
package operator

import (
	"context"
	"fmt"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/clock"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	runnable "sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/joshwrightcodes/bk-operator/api/v1alpha1"
	"github.com/joshwrightcodes/bk-operator/internal/buildkite"
	"github.com/joshwrightcodes/bk-operator/internal/controller"
	"github.com/joshwrightcodes/bk-operator/internal/kinds"
	"github.com/joshwrightcodes/bk-operator/internal/ledger"
	"github.com/joshwrightcodes/bk-operator/internal/settings"
)

// leaseName is the Lease that the replicas of one install compete for.
const leaseName = "bk-operator-leader"

// Options configures the manager. The command fills it from its flags.
type Options struct {
	// HealthAddress serves /healthz and /readyz.
	HealthAddress string
	// LeaderElection makes the replicas compete for a Lease.
	LeaderElection bool
	// Namespace is the namespace of the operator. It holds the Lease and the records of the install.
	Namespace string
	// SettingsFile holds the install settings.
	SettingsFile string
	// TokenFile holds the API token of Buildkite.
	TokenFile string
	// Logger receives the log.
	Logger logr.Logger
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
	file, err := settings.Open(options.SettingsFile)
	if err != nil {
		return err
	}

	manager, err := ctrl.NewManager(cluster, ctrl.Options{
		Scheme:                 Scheme(),
		Logger:                 options.Logger,
		HealthProbeBindAddress: options.HealthAddress,
		// A pass must not act on a status that is older than its own last write.
		Client: client.Options{Cache: &client.CacheOptions{EnableReadYourWritesConsistency: ptr.To(true)}},
		// controller-runtime serves Prometheus metrics on :8080 by default. The operator exports its
		// telemetry through OpenTelemetry only, so that endpoint stays off.
		Metrics:                 metricsserver.Options{BindAddress: "0"},
		LeaderElection:          options.LeaderElection,
		LeaderElectionID:        leaseName,
		LeaderElectionNamespace: options.Namespace,
		// The process ends as soon as the manager stops, so the next replica need not wait for the
		// Lease to expire.
		LeaderElectionReleaseOnCancel: true,
		// The name of a controller is the name of its kind, which is unique already. The check of
		// controller-runtime covers the whole process, and it would refuse a second operator in a test.
		Controller: config.Controller{SkipNameValidation: ptr.To(true)},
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

	if err := addKinds(ctx, manager, file, options); err != nil {
		return err
	}

	if err := manager.Start(ctx); err != nil {
		return fmt.Errorf("run the manager: %w", err)
	}

	return nil
}

// addKinds connects to Buildkite, checks that it is the organization of this install, and adds the
// controllers.
func addKinds(ctx context.Context, manager ctrl.Manager, file *settings.File, options Options) error {
	// Only the permissions and the limits of the deletions can change while the operator runs. The
	// client and the batched reads keep the settings of the start.
	initial, err := file.Current()
	if err != nil {
		return err
	}

	remote, err := buildkite.New(buildkite.Options{
		Organization:  initial.Organization,
		TokenFile:     options.TokenFile,
		MaxDriftShare: float64(initial.Drift.MaxShare),
		BaseURL:       initial.API.RESTURL,
		GraphQLURL:    initial.API.GraphQLURL,
	})
	if err != nil {
		return fmt.Errorf("make the Buildkite client: %w", err)
	}

	// The records of the install are outside the cache, because a stale count would allow more deletions.
	uncached, err := client.New(manager.GetConfig(), client.Options{Scheme: manager.GetScheme()})
	if err != nil {
		return fmt.Errorf("make the Kubernetes client: %w", err)
	}

	organization, _, err := remote.REST.Organizations.Get(
		buildkite.WithClass(ctx, buildkite.ClassChange), initial.Organization)
	if err != nil {
		return fmt.Errorf("read the organization %q: %w", initial.Organization, err)
	}

	if err := ledger.CheckOrganization(ctx, uncached, options.Namespace, organization.ID); err != nil {
		return err
	}

	shell := &controller.Shell{
		Client:   manager.GetClient(),
		Uncached: uncached,
		Events:   manager.GetEventRecorder("bk-operator"),
		Settings: func() (settings.Settings, error) {
			current, err := file.Current()
			current.Drift = initial.Drift

			return current, err
		},
		Deletions: ledger.NewDeletions(uncached, options.Namespace, clock.RealClock{}),
		Clock:     clock.RealClock{},
	}

	err = kinds.Add(ctx, manager, kinds.Options{
		Shell: shell, Buildkite: remote, DriftInterval: initial.Drift.Interval.Duration,
	})
	if err != nil {
		return err
	}

	if err := manager.Add(runnable.RunnableFunc(shell.ReportMetrics)); err != nil {
		return fmt.Errorf("add the metrics: %w", err)
	}

	return nil
}
