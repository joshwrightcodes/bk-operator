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

	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
)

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
	flags.StringVar(&options.MetricsAddress, "metrics-bind-address", "0",
		"the address that serves /metrics over plain HTTP, or 0 to serve no metrics")
	flags.BoolVar(&options.LeaderElection, "leader-elect", false,
		"hold a Lease, so that only one replica manages Buildkite")
	flags.StringVar(&options.LeaderElectionNamespace, "leader-election-namespace", "",
		"the namespace of the Lease (default: the namespace of the pod)")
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// The configuration comes from KUBECONFIG, then from the service account of the pod, then from
	// ~/.kube/config.
	cluster, err := config.GetConfig()
	if err != nil {
		_, _ = fmt.Fprintf(problems, "bk-operator: read the Kubernetes configuration: %v\n", err)

		return 1
	}

	options.Output = out

	if err := operator.Run(ctx, cluster, options); err != nil {
		_, _ = fmt.Fprintf(problems, "bk-operator: %v\n", err)

		return 1
	}

	return 0
}

func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}

	return value
}
