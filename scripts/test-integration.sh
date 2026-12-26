#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Run the integration tests against a real API server and etcd, which setup-envtest downloads. They
# run on the oldest and on the newest Kubernetes version that the project supports.
#
# Usage: scripts/test-integration.sh [--coverage]
#
#   --coverage   run the unit tests too, write build/coverage.out and build/coverage.html, and fail
#                when the total coverage is below the threshold
set -euo pipefail

# mise.toml sets both versions. setup-envtest checks each download against the index of the
# controller-tools project.
readonly OLDEST="${KUBERNETES_OLDEST:?run mise run integration}"
readonly NEWEST="${KUBERNETES_NEWEST:?run mise run integration}"
# The lowest total coverage, in percent, that passes. Raise it when the total rises.
readonly THRESHOLD=80

cd "$(git rev-parse --show-toplevel)"

use_version() {
	KUBEBUILDER_ASSETS="$(setup-envtest use "$1" --bin-dir "$PWD/build/envtest" -p path)"
	export KUBEBUILDER_ASSETS
	echo "integration: Kubernetes $1"
}

run_integration() {
	use_version "$1"
	go test -race -count=1 -tags integration ./test/integration/...
}

case "${1:-}" in
"")
	run_integration "$OLDEST"
	run_integration "$NEWEST"
	exit
	;;
--coverage) ;;
*)
	echo "usage: scripts/test-integration.sh [--coverage]" >&2
	exit 2
	;;
esac

# One version is enough for the coverage, because both run the same tests.
run_integration "$OLDEST"
use_version "$NEWEST"

# -coverpkg counts the statements that a test of another package runs, because the integration tests
# cover the manager. The generated code is left out.
packages="$(go list ./... | grep -v '/internal/repocheck$' | paste -sd, -)"
go test -race -count=1 -tags integration -covermode=atomic -coverpkg="$packages" \
	-coverprofile=build/coverage-all.out ./...
grep -v 'zz_generated' build/coverage-all.out >build/coverage.out
go tool cover -html=build/coverage.out -o build/coverage.html

total="$(go tool cover -func=build/coverage.out | awk '$1 == "total:" { sub(/%$/, "", $NF); print $NF }')"
[[ -n "$total" ]] || {
	echo "coverage: go tool cover printed no total" >&2
	exit 1
}
echo "coverage: the total is ${total}%, and the threshold is ${THRESHOLD}%"
awk -v total="$total" -v threshold="$THRESHOLD" 'BEGIN { exit !(total + 0 >= threshold + 0) }'
