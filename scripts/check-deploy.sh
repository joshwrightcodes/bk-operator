#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Lint the Helm charts, and validate what they render against the Kubernetes schemas.
#
# Usage: scripts/check-deploy.sh        (mise run check-deploy)
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

readonly KUBERNETES="1.37.0"
chart="deploy/helm/bk-operator"

helm lint --strict deploy/helm/bk-operator-crds
helm template crds deploy/helm/bk-operator-crds >/dev/null

for values in "$chart"/ci/good/*.yaml; do
	helm lint --strict "$chart" -f "$values"
	helm template bkop "$chart" --namespace bk-operator -f "$values" |
		kubeconform -strict -summary -kubernetes-version "$KUBERNETES" -
done

# Each bad file has to fail on the schema. A lint that passes, or that fails for another reason, means
# that the schema lost a rule.
for values in "$chart"/ci/bad/*.yaml; do
	if out="$(helm lint --strict "$chart" -f "$values" 2>&1)"; then
		echo "check-deploy: $values lints clean, so the schema lost a rule" >&2
		exit 1
	fi
	case "$out" in
	*"values don't meet the specifications of the schema"*) echo "refused as expected: $values" ;;
	*)
		printf '%s\n' "$out" >&2
		echo "check-deploy: $values failed, but not on the schema" >&2
		exit 1
		;;
	esac
done
