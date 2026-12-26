# Install

You need Kubernetes 1.36 or later, Helm, and a Buildkite API token. There is no release yet, so
these steps use the charts of this repository and an image that you build.

## The token

Create an [API access token](https://buildkite.com/user/api-access-tokens) with access to the
organization. Use a Buildkite user that nothing else uses, because the rate limit is for each user.
The token needs these scopes:

* `read_organizations`, for every install.
* The scopes on the [reference page](kinds/cluster.md) of each kind that you use.

```sh
kubectl create namespace bk-operator
kubectl -n bk-operator create secret generic buildkite --from-file=token=./token
```

To replace the token, change the Secret. The operator uses the new token without a restart, after
the kubelet updates the file. Wait for two minutes before you revoke the old one.

## The charts

```sh
helm install crds deploy/helm/bk-operator-crds
helm install bkop deploy/helm/bk-operator --namespace bk-operator \
  --set organization=<slug> --set credentials.secretName=buildkite
```

The comments in the
[values file](../deploy/helm/bk-operator/values.yaml) explain each setting. An install belongs to
one organization: at its first start, the operator records the ID of the organization in the
ConfigMap `bk-operator-organization`, and it stops if a later start finds another one.

Give the ClusterRole `bk-operator-platform-editor` to the platform team.

## The first resource

```sh
kubectl apply -f - <<'YAML'
apiVersion: buildkite.wright.codes/v1alpha1
kind: Cluster
metadata:
  name: production
spec:
  name: Production
YAML
kubectl get clusters.buildkite.wright.codes
```

`Synced` is `True` when Buildkite matches the spec. Otherwise the column `Reason` says why, and the
[target design](architecture/target-design.md#4-shape-of-a-resource) lists the reasons.

## Uninstall

`helm uninstall` leaves the definitions, the resources, and the objects in Buildkite. The
[target design](architecture/target-design.md#21-definitions) gives the steps to remove everything
from Kubernetes.
