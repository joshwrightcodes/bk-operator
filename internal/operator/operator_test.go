// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package operator_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/client-go/rest"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
)

// The manager listens before it calls the cluster, so this needs no API server. The integration
// tests cover a manager that starts.
func TestAnAddressThatCannotBeServedStopsTheOperator(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.yaml")
	if err := os.WriteFile(settings, []byte("organization: example\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := operator.Run(t.Context(), &rest.Config{Host: "127.0.0.1:1"}, operator.Options{
		HealthAddress: "not an address",
		SettingsFile:  settings,
	})
	if err == nil || !strings.Contains(err.Error(), "create the manager") {
		t.Errorf("err = %v, want one about the creation of the manager", err)
	}
}

func TestTheOperatorNeedsItsSettings(t *testing.T) {
	err := operator.Run(t.Context(), &rest.Config{Host: "127.0.0.1:1"}, operator.Options{SettingsFile: "missing.yaml"})
	if err == nil || !strings.Contains(err.Error(), "read the settings") {
		t.Errorf("err = %v, want one about the settings", err)
	}
}
