#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# SPDX-FileCopyrightText: 2026 The bk-operator Authors
# Install the charts on a kind cluster with a fake Buildkite API, and run the life of one Cluster.
#
# Usage: scripts/smoke.sh [oldest|newest]        (mise run smoke)
#
#   oldest, newest   the Kubernetes version of mise.toml; the default is newest
#
# Environment:
#   KEEP   1 keeps the cluster after the run, for a person who wants to look at it
set -euo pipefail

readonly CLUSTER="bk-operator-smoke"
readonly NAMESPACE="bk-operator"

case "${1:-newest}" in
oldest) version="${KUBERNETES_OLDEST:?run mise run smoke}" ;;
newest) version="${KUBERNETES_NEWEST:?run mise run smoke}" ;;
*)
	echo "usage: scripts/smoke.sh [oldest|newest]" >&2
	exit 2
	;;
esac
readonly NODE="bk-operator-node:v$version"

cd "$(git rev-parse --show-toplevel)"

# A kubeconfig of its own, so that the run never changes the current context of the developer.
mkdir -p build
export KUBECONFIG="$PWD/build/smoke.kubeconfig"

forward=""
cleanup() {
	status=$?
	[[ -z "$forward" ]] || kill "$forward" 2>/dev/null || true
	if [[ $status -ne 0 ]]; then
		echo "smoke: failed; the state of the cluster follows" >&2
		kubectl -n "$NAMESPACE" get pods,leases,configmaps -o wide >&2 || true
		kubectl get clusters.buildkite.wright.codes -o yaml >&2 || true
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

# The kind project publishes images for some versions only, so this builds the one that the other tests
# use too, from the release of Kubernetes.
docker image inspect "$NODE" >/dev/null 2>&1 ||
	kind build node-image --type release --image "$NODE" "v$version"

kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
kind create cluster --name "$CLUSTER" --image "$NODE" --wait 120s

KO_DOCKER_REPO=ko.local/bk-operator ko build --local --bare --tags smoke ./cmd/bk-operator
KO_DOCKER_REPO=ko.local/fakebuildkite ko build --local --bare --tags smoke ./test/smoke/fakebuildkite
kind load docker-image ko.local/bk-operator:smoke ko.local/fakebuildkite:smoke --name "$CLUSTER"

kubectl create namespace "$NAMESPACE"
kubectl -n "$NAMESPACE" apply -f test/smoke/fakebuildkite.yaml
kubectl -n "$NAMESPACE" rollout status deployment/fakebuildkite --timeout 60s

helm install crds deploy/helm/bk-operator-crds
helm install bkop deploy/helm/bk-operator --namespace "$NAMESPACE" \
	--set image.repository=ko.local/bk-operator --set image.tag=smoke \
	--set image.pullPolicy=Never --set replicas=2 \
	--set organization=example --set credentials.secretName=buildkite \
	--set api.restURL="http://fakebuildkite:8080" \
	--set api.graphqlURL="http://fakebuildkite:8080/graphql" \
	--set 'networkPolicy.buildkite.ports={8080}' --wait --timeout 180s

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

kubectl -n "$NAMESPACE" port-forward service/fakebuildkite 18080:8080 >/dev/null &
forward=$!

# expect waits until the clusters of the fake Buildkite, as "name: description", are the given text.
expect() {
	local got=""
	for _ in $(seq 1 30); do
		got="$(curl -sf -H "Authorization: Bearer fake-token" \
			http://127.0.0.1:18080/v2/organizations/example/clusters |
			jq -r 'map("\(.name): \(.description)") | join(", ")' || true)"
		[[ "$got" == "$1" ]] && return
		sleep 1
	done
	echo "smoke: Buildkite has \"$got\", want \"$1\"" >&2
	exit 1
}

kubectl apply -f - <<'YAML'
apiVersion: buildkite.wright.codes/v1alpha1
kind: Cluster
metadata:
  name: smoke
spec:
  name: Smoke
  description: first
YAML
kubectl wait clusters.buildkite.wright.codes/smoke --for condition=Synced --timeout 60s
expect "Smoke: first"

kubectl patch clusters.buildkite.wright.codes smoke --type merge -p '{"spec":{"description":"second"}}'
expect "Smoke: second"

kubectl delete clusters.buildkite.wright.codes smoke --timeout 60s
expect ""

# An uninstall leaves the definitions, the resources, and the objects in Buildkite.
kubectl create -f - <<'YAML'
apiVersion: buildkite.wright.codes/v1alpha1
kind: Cluster
metadata:
  name: kept
spec:
  name: Kept
  description: stays
YAML
kubectl wait clusters.buildkite.wright.codes/kept --for condition=Synced --timeout 60s
helm uninstall bkop --namespace "$NAMESPACE" --wait
helm uninstall crds --wait
kubectl get clusters.buildkite.wright.codes kept >/dev/null
expect "Kept: stays"
echo "smoke: Kubernetes $version ran the life of a Cluster, and the uninstall kept its object"
