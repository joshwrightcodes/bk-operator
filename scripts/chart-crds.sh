#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Make the CRDs that controller-gen wrote safe to use as templates of a Helm chart.
#
# Usage: scripts/chart-crds.sh <directory>        (scripts/generate.sh runs it)
#
# Two changes are necessary:
#   - Helm reads "{{" as the start of an action, and a comment of a field can contain it. Each "{{"
#     becomes an action that prints it. The backquotes work inside each quote style of YAML.
#   - Helm deletes a CRD when its chart is uninstalled, and Kubernetes then deletes each resource of
#     that kind. The annotation helm.sh/resource-policy makes Helm keep the CRD.
set -euo pipefail

directory="${1:?usage: scripts/chart-crds.sh <directory>}"

for crd in "$directory"/*.yaml; do
	# Without a match, bash keeps the pattern as it is. There is no CRD before the first kind.
	[[ -e "$crd" ]] || continue
	# perl, because sed -i differs between GNU and BSD.
	perl -pi -e '
		s/\{\{/{{ `{{` }}/g;
		s/^(    )(controller-gen\.kubebuilder\.io\/version: .*)$/$1$2\n$1helm.sh\/resource-policy: keep/;
	' "$crd"
	grep -q '^    helm.sh/resource-policy: keep$' "$crd" || {
		echo "chart-crds: $crd has no annotation of controller-gen, so the policy has no place" >&2
		exit 1
	}
done
