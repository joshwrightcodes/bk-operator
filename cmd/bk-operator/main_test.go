// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheExitStatusTellsAUsageErrorFromAFailure(t *testing.T) {
	// A kubeconfig that does not exist, so that no case can reach a cluster of the developer.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("POD_NAMESPACE", "")

	tests := map[string]struct {
		args     []string
		status   int
		out      string
		problems string
	}{
		"version":             {[]string{"-version"}, 0, "bk-operator unknown (unknown)", ""},
		"help":                {[]string{"-h"}, 0, "", "health-probe-bind-address"},
		"unknown flag":        {[]string{"-nope"}, 2, "", "nope"},
		"unexpected argument": {[]string{"serve"}, 2, "", `unexpected argument "serve"`},
		"no namespace":        {nil, 2, "", "set -namespace"},
		"no cluster":          {[]string{"-namespace", "default"}, 1, "", "read the Kubernetes configuration"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var out, problems bytes.Buffer

			if got := run(test.args, &out, &problems); got != test.status {
				t.Errorf("status = %d, want %d (%s)", got, test.status, problems.String())
			}

			if !strings.Contains(out.String(), test.out) {
				t.Errorf("output = %q, want it to contain %q", out.String(), test.out)
			}

			if !strings.Contains(problems.String(), test.problems) {
				t.Errorf("problems = %q, want them to contain %q", problems.String(), test.problems)
			}
		})
	}
}
