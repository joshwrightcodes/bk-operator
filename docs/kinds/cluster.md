# Cluster

A `Cluster` is a [Buildkite cluster](https://buildkite.com/docs/pipelines/security/clusters). It is
cluster-scoped, so the platform team owns it.

```yaml
apiVersion: buildkite.wright.codes/v1alpha1
kind: Cluster
metadata:
  name: production
spec:
  name: Production
  description: Deploys to production
  emoji: ":rocket:"
  color: "#BADA55"
  allowedNamespaces:
    from: Selector
    selector:
      matchLabels:
        kubernetes.io/metadata.name: payments
```

| Field | Meaning |
|---|---|
| `managementPolicy` | `Full`, the default, or `ObserveOnly` |
| `deletionPolicy` | `Delete`, the default, or `Orphan` |
| `externalID` | The UUID of a cluster that exists, to adopt it. It cannot change after it is set. |
| `allowedNamespaces` | The namespaces whose resources can use the cluster. The default allows none. |
| `name` | The name in Buildkite. The operator finds the cluster by it. |
| `description`, `emoji`, `color` | Optional. The operator does not manage a field that you leave out, and an empty value clears it. |

* **Scopes of the token.** `read_clusters` and `write_clusters`.
* **Deletion.** Buildkite can refuse the deletion of a cluster that still has objects. The resource
  then reports `RequestRefused` with the message of Buildkite, and the operator tries again.
* **Two clusters with one name.** The operator creates no cluster whose name is in use. It reports
  `AlreadyExists`, and `externalID` adopts the cluster that exists.

## Not supported yet

These settings of the Terraform resource have no field yet:

* `agent_tracing_service_uuid`, which refers to a notification service.
* `hosted_git_mirror_enabled` and `hosted_container_cache_enabled`, which need a hosted queue.
* The default queue, which comes with the kind `ClusterQueue`.
