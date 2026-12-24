// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

package operator_test

import (
	"io"
	"strings"
	"testing"

	"k8s.io/client-go/rest"

	"github.com/joshwrightcodes/bk-operator/internal/operator"
)

// The manager listens before it calls the cluster, so this needs no API server. The integration
// tests cover a manager that starts.
func TestAnAddressThatCannotBeServedStopsTheOperator(t *testing.T) {
	err := operator.Run(t.Context(), &rest.Config{Host: "127.0.0.1:1"}, operator.Options{
		HealthAddress:  "not an address",
		MetricsAddress: "0",
		Output:         io.Discard,
	})
	if err == nil || !strings.Contains(err.Error(), "create the manager") {
		t.Errorf("err = %v, want one about the creation of the manager", err)
	}
}
