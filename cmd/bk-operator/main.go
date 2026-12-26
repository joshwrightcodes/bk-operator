// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Command bk-operator runs the Kubernetes operator that manages the objects of a Buildkite
// organization.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
	"github.com/joshwrightcodes/bk-operator/internal/telemetry"
)

// flushTimeout is how long the operator waits at its end for the export of the last telemetry.
const flushTimeout = 5 * time.Second

// The release build sets these through ldflags. A development build leaves them empty.
var (
	version string
	commit  string
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main with its inputs and its outputs given, so that a test can call it.
func run(args []string, out, problems io.Writer) int {
	flags := flag.NewFlagSet("bk-operator", flag.ContinueOnError)
	flags.SetOutput(problems)

	var options operator.Options

	flags.StringVar(&options.HealthAddress, "health-probe-bind-address", ":8081",
		"the address that serves /healthz and /readyz")
	flags.BoolVar(&options.LeaderElection, "leader-elect", false,
		"hold a Lease, so that only one replica manages Buildkite")
	flags.StringVar(&options.Namespace, "namespace", os.Getenv("POD_NAMESPACE"),
		"the namespace of the operator, for its Lease and its records (default: $POD_NAMESPACE)")
	flags.StringVar(&options.SettingsFile, "settings", "/etc/bk-operator/settings/settings.yaml",
		"the file with the install settings")
	flags.StringVar(&options.TokenFile, "token-file", "/etc/bk-operator/credentials/token",
		"the file with the Buildkite API token")
	showVersion := flags.Bool("version", false, "print the version and stop")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}

		return 2
	}

	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(problems, "bk-operator: unexpected argument %q\n", flags.Arg(0))

		return 2
	}

	if *showVersion {
		_, _ = fmt.Fprintf(out, "bk-operator %s (%s)\n", orUnknown(version), orUnknown(commit))

		return 0
	}

	if options.Namespace == "" {
		_, _ = fmt.Fprintln(problems, "bk-operator: set -namespace or POD_NAMESPACE")

		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// The configuration comes from KUBECONFIG, then from the service account of the pod, then from
	// ~/.kube/config.
	cluster, err := config.GetConfig()
	if err != nil {
		_, _ = fmt.Fprintf(problems, "bk-operator: read the Kubernetes configuration: %v\n", err)

		return 1
	}

	export, err := telemetry.Start(ctx, telemetry.Options{
		Version: orUnknown(version), Output: problems, Getenv: os.Getenv,
	})
	if err != nil {
		_, _ = fmt.Fprintf(problems, "bk-operator: start the telemetry: %v\n", err)

		return 1
	}

	options.Logger = export.Logger

	// controller-runtime and client-go each keep a global logger. Without these, their records are
	// lost or leave in another format.
	log.SetLogger(options.Logger)
	klog.SetLogger(options.Logger)

	status := 0

	if err := operator.Run(ctx, cluster, options); err != nil {
		// The log carries the error too, so that it reaches the collector.
		options.Logger.Error(err, "the operator stopped")

		status = 1
	}

	// The context of the signal is over at this point.
	flush, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()

	if err := export.Stop(flush); err != nil {
		_, _ = fmt.Fprintf(problems, "bk-operator: export the last telemetry: %v\n", err)
	}

	return status
}

func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}

	return value
}
