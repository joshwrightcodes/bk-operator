#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Write the deep copy code of api/ and the CRDs of deploy/helm/bk-operator-crds from the API types.
#
# Usage: scripts/generate.sh        (mise run generate)
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# A kind that is gone leaves its old files behind, so each run starts from none.
find api -name 'zz_generated.deepcopy.go' -delete
find deploy/helm/bk-operator-crds/templates -name '*.yaml' -delete

controller-gen \
	object:headerFile=scripts/boilerplate.go.txt \
	crd output:crd:dir=deploy/helm/bk-operator-crds/templates \
	paths=./api/...
./scripts/chart-crds.sh deploy/helm/bk-operator-crds/templates
echo "generate: the deep copy code and the CRDs are written"
