// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 The bk-operator Authors

// Command fakebuildkite serves the fake Buildkite API of the tests, for the smoke test on kind.
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/joshwrightcodes/bk-operator/test/fakebuildkite"
)

func main() {
	server := &http.Server{
		Addr:              ":8080",
		Handler:           fakebuildkite.NewHandler(fakebuildkite.Options{Limits: fakebuildkite.Unlimited()}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	fmt.Fprintln(os.Stderr, server.ListenAndServe())
	os.Exit(1)
}
