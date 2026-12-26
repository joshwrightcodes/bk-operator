#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Install the charts on a kind cluster, and pass when two replicas are ready and one holds the Lease.
#
# Usage: scripts/smoke.sh        (mise run smoke)
#
# Environment:
#   KEEP   1 keeps the cluster after the run, for a person who wants to look at it
set -euo pipefail

readonly CLUSTER="bk-operator-smoke"
readonly NAMESPACE="bk-operator"

cd "$(git rev-parse --show-toplevel)"

# A kubeconfig of its own, so that the run never changes the current context of the developer.
mkdir -p build
export KUBECONFIG="$PWD/build/smoke.kubeconfig"

cleanup() {
	status=$?
	if [[ $status -ne 0 ]]; then
		echo "smoke: failed; the state of the cluster follows" >&2
		kubectl -n "$NAMESPACE" get pods,leases -o wide >&2 || true
		kubectl -n "$NAMESPACE" get events --sort-by=.lastTimestamp >&2 || true
		kubectl -n "$NAMESPACE" logs -l app.kubernetes.io/name=bk-operator --tail=40 >&2 || true
	fi
	if [[ "${KEEP:-}" == "1" ]]; then
		echo "smoke: the cluster $CLUSTER stays; its kubeconfig is $KUBECONFIG" >&2
	else
		kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
	fi
	exit "$status"
}
trap cleanup EXIT

kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
kind create cluster --name "$CLUSTER" --wait 120s

KO_DOCKER_REPO=ko.local/bk-operator ko build --local --bare --tags smoke ./cmd/bk-operator
kind load docker-image ko.local/bk-operator:smoke --name "$CLUSTER"

helm install crds deploy/helm/bk-operator-crds
helm install bkop deploy/helm/bk-operator --namespace "$NAMESPACE" --create-namespace \
	--set image.repository=ko.local/bk-operator --set image.tag=smoke \
	--set image.pullPolicy=Never --set replicas=2 --wait --timeout 180s

holder=""
for _ in $(seq 1 30); do
	holder="$(kubectl -n "$NAMESPACE" get lease bk-operator-leader \
		-o 'jsonpath={.spec.holderIdentity}' 2>/dev/null || true)"
	[[ -n "$holder" ]] && break
	sleep 1
done
[[ -n "$holder" ]] || {
	echo "smoke: no replica holds the Lease" >&2
	exit 1
}
echo "smoke: two replicas are ready, and $holder holds the Lease"
