---
status: proposed
date: 2026-12-24
approved:
owner: the maintainers
---
# bk-operator — Target design

## Related documents

* [Product requirements](../product/requirements.md)
* [Decision records](../adrs/README.md)
* [Glossary](../glossary.md)

## Conventions

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT", "SHOULD", "SHOULD NOT",
"RECOMMENDED", "NOT RECOMMENDED", "MAY", and "OPTIONAL" in this document are to be
interpreted as described in BCP 14 [RFC 2119] [RFC 8174] when, and only when, they appear in
all capitals, as shown here.

No part of this design has run against Buildkite yet. An assumption links to its open question in
the [requirements](../product/requirements.md#6-open-questions).

## 1. Overview

The operator is one Go process that uses controller-runtime ([ADR-0001](../adrs/0001-build-a-native-operator.md)). It watches the custom
resources of the group `buildkite.wright.codes`, and it changes the objects of one Buildkite
organization to match them. A second command, `bk-migrate`, converts Terraform state into manifests.

```text
custom resources ──> shared reconciler ──> adapter of the kind ──> rate budget ──> Buildkite API
                          │    ▲                                                        │
                          ▼    └──────────────── snapshot <── batched reads <───────────┘
                    status, events, Secrets
```

| Component | Work |
|---|---|
| Shared reconciler | Finalizers, conditions, references, adoption, creates, deletion, and requeues |
| Adapter | For one kind: `Observe`, `Create`, `Update`, `Delete`, `FindByKey`, and the comparison of fields |
| Snapshot | The result of the last batched read of each kind |
| Rate budget | The order and the pace of every call to Buildkite |
| Buildkite client | `go-buildkite` for REST, `genqlient` for GraphQL, and small REST calls for the gaps |

Two replicas MAY run. Leader election keeps one active, because the budget and the snapshot belong
to one process.

## 2. Install settings

**Implements.** [PR-013](../product/requirements.md#pr-013)

| Setting | Meaning | Default |
|---|---|---|
| `organization` | The slug of the Buildkite organization | Required |
| `credentials.secretName` | The Secret with the API token, in the namespace of the operator | Required |
| `adoption.allowedNamespaces` | The namespaces that can observe or adopt an existing object | None |
| `rawIDs.allowedNamespaces` | The namespaces that can use raw Buildkite IDs in references | None |
| `watchNamespaces` | The namespaces that the operator reads | All |
| `drift.interval` | The time between two checks of an object | 1 hour |
| `drift.detailInterval` | The time between two checks of a setting that needs its own request | 24 hours |
| `drift.maxShare` | The largest part of the API allowance for drift checks | 50% |
| `deletion.maxPerHour` | The most objects that the operator deletes or archives in an hour. `0` stops all deletions. | 50 |
| `signing.keys` | The KMS keys that pipelines can sign with. Each has a name, a key, and its `allowedNamespaces`. | None |
| `previews` | The preview kinds that are on | None |

These settings are Helm values. Cluster-scoped resources do not need the two namespace lists,
because only the platform team can write them.

## 3. Kinds

**Implements.** [PR-001](../product/requirements.md#pr-001), [PR-002](../product/requirements.md#pr-002), [PR-009](../product/requirements.md#pr-009)

The 34 Terraform resources become 31 kinds and 3 fields ([PR-001](../product/requirements.md#pr-001)). Cluster-scoped kinds belong to
the platform team ([ADR-0002](../adrs/0002-scope-kinds-by-owner-and-require-consent.md)).

| Terraform resource | Kind or field | Scope | On delete |
|---|---|---|---|
| `cluster` | `Cluster` | Cluster | Delete |
| `cluster_default_queue` | `Cluster.spec.defaultQueueRef` | — | — |
| `cluster_queue` | `ClusterQueue` | Namespace | Delete |
| `cluster_maintainer` | `ClusterMaintainer` | Namespace | Delete |
| `cluster_agent_token` | `ClusterAgentToken` | Namespace | Delete (revoke) |
| `agent_token` | `AgentToken` | Namespace | Delete (revoke) |
| `cluster_secret` | `ClusterSecret` | Namespace | Delete |
| `cluster_agent_trust_policy` | `ClusterAgentTrustPolicy` | Namespace | Delete |
| `cluster_agent_image` | `ClusterAgentImage` | Namespace | Delete |
| `pipeline` | `Pipeline` | Namespace | Archive |
| `pipeline_webhook` | `Pipeline.spec.webhook` | — | — |
| `signed_pipeline_steps` | `Pipeline.spec.signing` | — | — |
| `pipeline_schedule` | `PipelineSchedule` | Namespace | Delete |
| `pipeline_webhook_trigger` | `PipelineWebhookTrigger` | Namespace | Delete |
| `pipeline_team` | `PipelineTeam` | Namespace | Delete |
| `pipeline_template` | `PipelineTemplate` | Cluster | Delete |
| `team` | `Team` | Cluster | Delete |
| `team_member` | `TeamMember` | Cluster | Delete |
| `organization` | `Organization` | Cluster | Leave |
| `organization_pipeline_settings` | `OrganizationPipelineSettings` | Cluster | Leave |
| `organization_banner` | `OrganizationBanner` | Cluster | Delete |
| `organization_rule` | `OrganizationRule` | Cluster | Delete |
| `organization_membership` | `OrganizationMembership` | Cluster | Delete, after a choice |
| `notification_service` | `NotificationService` | Cluster | Delete |
| `workload_identity` | `WorkloadIdentity` | Cluster | Delete |
| `portal` | `Portal` | Cluster | Delete |
| `test_suite` | `TestSuite` | Namespace | Delete |
| `test_suite_team` | `TestSuiteTeam` | Namespace | Delete |
| `test_suite_workflow` | `TestSuiteWorkflow` | Namespace | Delete |
| `registry` | `Registry` | Namespace | Delete |
| `team_registry` | `TeamRegistry` | Namespace | Delete |
| `cluster_cache_registry` (preview) | `ClusterCacheRegistry` | Namespace | Delete |
| `deployable` (preview) | `Deployable` | Namespace | Archive |
| `release_resource` (preview) | `ReleaseResource` | Namespace | Archive |

Notes:

* `Organization` and `OrganizationPipelineSettings` are settings kinds. With `OrganizationBanner`,
  each allows one resource, with the name `default`.
* The Terraform provider clears the IP allowlists when it destroys `organization`. The operator
  leaves them, because an empty allowlist opens the API to every address.
* `PipelineWebhookTrigger` and `WorkloadIdentity` also depend on Buildkite previews (checked
  2026-12-24), so they are off by default too ([PR-002](../product/requirements.md#pr-002)).
* A cluster-scoped kind that uses a Secret uses one in the namespace of the operator.

## 4. Shape of a resource

**Implements.** [PR-003](../product/requirements.md#pr-003), [PR-004](../product/requirements.md#pr-004), [PR-005](../product/requirements.md#pr-005), [PR-010](../product/requirements.md#pr-010)

```yaml
apiVersion: buildkite.wright.codes/v1alpha1
kind: Pipeline
metadata:
  name: checkout-api
  namespace: payments
spec:
  managementPolicy: Full        # or ObserveOnly
  deletionPolicy: Archive       # or Orphan
  # externalID: <uuid>          # only to adopt an existing pipeline
  name: Checkout API
  repository: git@github.com:example/checkout-api.git
  clusterRef:
    name: production
    defaultTeamRef:
    name: payments
  # slug: checkout-api          # only to choose the slug
  # archived: true              # only to manage the archive state
  steps: |
    steps:
      - command: make test
status:
    externalID: 0193a3e8-0000-7000-8000-000000000000
  graphqlID: UGlwZWxpbmUtLS0wMTkzYTNlOA==
  slug: checkout-api
  observedGeneration: 1
  lastDriftCheck: "2026-12-24T12:00:00Z"
  conditions:
    - type: Ready
      status: "True"
      reason: Available
    - type: Synced
      status: "True"
      reason: InSync
```

Rules for every kind:

* An optional field that the spec leaves out is not managed. The operator does not write it, and it
  does not report a difference. To clear a value, set it to its empty value.
* The API has no defaults for Buildkite settings. A default would silently become a managed value.
* A CEL rule refuses a change to a field that Buildkite cannot update ([PR-005](../product/requirements.md#pr-005)). `externalID`
  cannot change after it is set.
* `Ready` says that the object exists and can be used. `Synced` says that it matches the spec.

| Reason | Meaning | Who acts |
|---|---|---|
| `ReferenceNotReady` | A referenced resource does not exist, or has no external ID yet | Nobody: the operator tries again |
| `ReferenceNotAllowed` | The shared object does not allow this namespace | Platform team |
| `ParentObserveOnly` | The parent in the same namespace is observe-only, and this resource is not | User |
| `AlreadyExists` | Buildkite has an object with this key, and the resource does not name its ID | User |
| `ExternalObjectArchived` | The pipeline is archived, so Buildkite refuses the update | User |
| `AdoptionNotAllowed` | The namespace cannot adopt objects | Platform team |
| `OwnershipConflict` | Another resource manages the same object | User |
| `CreateUncertain` | The operator cannot tell if a create succeeded | User |
| `ExternalObjectMissing` | The object is not in Buildkite any more | User |
| `DriftDetected` | An observe-only resource differs from Buildkite | User |
| `DeletionBlocked` | Other resources still refer to this one | User |
| `DeletionHeld` | The hourly limit for deletions is used up | Nobody, or the platform team raises the limit |
| `RateLimited` | The API allowance is used up | Nobody: the operator tries again |
| `RequestRefused` | Buildkite refused the request, and the message has its error | User |

### 4.1 Pipeline fields that need care

* **Cluster.** A create needs `clusterRef`, or `clusterID` where raw IDs are allowed. Without a
  cluster, Buildkite puts the pipeline in the [default cluster](https://buildkite.com/docs/pipelines/security/clusters/manage) of the organization, and nobody
  consented. A CEL rule refuses the removal of `clusterRef`, because the pipeline would stay in the
  cluster without a check. An adopted pipeline can leave the field out, and it stays where it is.
* **Team.** `defaultTeamRef` gives a team full access when the pipeline is created. When Teams is
  on, only an administrator can create a pipeline without a team, and a `PipelineTeam` needs the
  pipeline first. Other teams use `PipelineTeam`. A `PipelineTeam` for the default team reports
  `OwnershipConflict`.
* **Slug.** REST paths use the slug, and a new name also gives a pipeline a new slug. The operator
  therefore sends the current slug with each new name, so a rename keeps the URLs. The Terraform
  provider lets the slug change. `spec.slug` changes the slug. If the slug after a create is not the
  one that `spec.slug` asked for, the resource reports `Synced=False` ([Q-08](../product/requirements.md#q-08)).
* **Archive state.** `archived` is not managed when the spec leaves it out. The operator unarchives
  before other changes and archives after them, because Buildkite refuses updates to an archived
  pipeline. If the state is not managed and an archived pipeline differs from the spec, the resource
  reports `ExternalObjectArchived`.

## 5. Lifecycle

### 5.1 Order of a reconcile

1. If the resource has a deletion timestamp, go to section 5.6.
2. Check the references and the consent (section 6).
3. Check that no other resource has the same external ID.
4. If the status has no external ID, adopt or create.
5. Compare the object with the spec, and update the object if the policy is `Full`.
6. Write the status, and wait for the next change or drift check.

### 5.2 Create

**Implements.** [PR-006](../product/requirements.md#pr-006)

[ADR-0004](../adrs/0004-prove-ownership-before-a-write.md) gives the reasons for this sequence.

1. Search Buildkite by the key of the kind. If an object matches, stop with `AlreadyExists`. The
   message does not show the ID or the values of that object.
2. Write `status.pendingCreate` with an attempt ID and the time. The write carries the resource
   version, so a reconciler with an old copy fails here.
3. Send the create.
4. If the response has a one-time value, write the Secret. An annotation on the Secret holds the
   external ID.
5. Write `status.externalID`, `status.graphqlID`, and the slug if the kind has one. Remove
   `pendingCreate`.

The result of the create decides what happens to the record:

| Result | Meaning |
|---|---|
| A REST 4xx, other than 408 | Nothing was created. Remove the record. |
| A GraphQL response with the new object, with or without errors | Created. Continue at step 4, and report the errors. |
| A GraphQL error that is on the list of known refusals ([Q-09](../product/requirements.md#q-09)) | Nothing was created. Remove the record. |
| Any other GraphQL error, also with HTTP 200 | Unknown. Keep the record. |
| A timeout, a 5xx, or a restart | Unknown. Keep the record. |

When the record is still there, the operator does the first step that applies:

| Finding | Action |
|---|---|
| The Secret of this attempt has the external ID of a new match | Continue at step 5 |
| One new object matches the key | Save its ID. For a kind with a one-time value, stop with `CreateUncertain`, because the value is lost. |
| No new object matches, after a delay ([Q-04](../product/requirements.md#q-04)) | Remove the record, and start again at step 1 |
| Anything else | Stop with `CreateUncertain`, and name the objects |

A new match has the right key and is not older than the record. The operator checks this also for
the ID in the Secret, because a user can edit that annotation.

A person clears `CreateUncertain` with the annotation
`buildkite.wright.codes/retry-create: <attempt ID>`, after a check of Buildkite.

The key is a unique name or key where the kind has one. For a pipeline, it is the name, and also the
slug if the spec sets it. For other kinds, it is the description or the label, within the parent
object, and the API requires it. Buildkite lets these repeat, but the operator does not create a
repeat. A revoked token does not count as a match.

### 5.3 Adopt

**Implements.** [PR-007](../product/requirements.md#pr-007), [PR-008](../product/requirements.md#pr-008)

A resource with `spec.externalID` adopts that object. The namespace has to be in
`adoption.allowedNamespaces`. The operator checks this before each first connection to an object
that exists: by ID or by key, and for `Full` and `ObserveOnly`. Without the permission, the resource
stops with `AdoptionNotAllowed`, and its status shows nothing of the object.

Adoption does not change the archive state of a pipeline, unless the spec sets `archived`.

An observe-only resource does not own its object, so it does not conflict with an owner.

### 5.4 Drift

**Implements.** [PR-003](../product/requirements.md#pr-003), [PR-011](../product/requirements.md#pr-011)

Each kind has a batched read that fills the snapshot ([ADR-0003](../adrs/0003-read-in-batches-within-one-rate-budget.md)).
When the snapshot differs from the spec, or has no such object, the operator reads the object on
its own, by its ID. A read by slug is not enough, because a rename in Buildkite changes the slug.
The operator acts only on that second read. It ignores a snapshot that is older than its own last
write to the object.

An object that is missing in the second read gets `ExternalObjectMissing`. The operator does not
create it again ([PR-011](../product/requirements.md#pr-011)). To create it again, the user deletes the resource and applies it.

Some values cannot be compared, because Buildkite does not return them. An example is the value of a
cluster secret. The reference page of each kind lists them.

A few settings need one request for each object, such as `github_webhooks_enabled` of a pipeline.
The operator reads them at `drift.detailInterval`, and only for a resource that sets them. For 2,000
pipelines, a daily check uses about 3% of the REST allowance, and an hourly check would use 67%.

### 5.5 Observe-only

**Implements.** [PR-018](../product/requirements.md#pr-018)

With `managementPolicy: ObserveOnly`, the client of the operator refuses each write, so a mistake in
an adapter cannot send one. `status.differences` lists each field, with the declared and the actual
value. For a secret field, it gives only the name of the field.

An observe-only resource without `externalID` looks its object up by its key, with the permission of
section 5.3. This replaces the Terraform data sources for one object. Other resources can refer to
it. However, a resource with the policy `Full` cannot have an observe-only parent in its own
namespace, and it stops with `ParentObserveOnly`. Otherwise a schedule or a team access could change
a pipeline that the namespace only observes. A cluster-scoped parent has its own consent, so this
rule leaves it out. A change to `Full` needs `externalID`, as every adoption does.

### 5.6 Delete

**Implements.** [PR-026](../product/requirements.md#pr-026), [PR-009](../product/requirements.md#pr-009), [PR-010](../product/requirements.md#pr-010), [PR-012](../product/requirements.md#pr-012)

A finalizer keeps the resource until its object is handled.

1. If the policy is `ObserveOnly` or `Orphan`, remove the finalizer.
2. If other resources refer to this one, wait with `DeletionBlocked`. `Cluster.spec.defaultQueueRef`
   does not count, because the queue already refers to the cluster.
3. If the limit of the hour is used up, wait with `DeletionHeld`.
4. Archive or delete the object in `status.externalID`. A 404 counts as done.
5. Remove the finalizer.

Because of step 2, the schedules of a pipeline go before the operator archives it. This matters
because the API refuses changes to an archived pipeline. If a namespace is deleted, all its
resources go, so nothing stays blocked.

If `status.pendingCreate` is present, the operator resolves it first. It never deletes an object
that it cannot prove it created or adopted.

`deletion.maxPerHour` protects against a bad GitOps prune or a deleted namespace
([PR-026](../product/requirements.md#pr-026)). The count is in a ConfigMap, so a restart does not reset it. The first
held deletion records an event and raises a metric. To stop the damage, the platform team sets the
limit to `0`. Users then set `deletionPolicy: Orphan` on the waiting resources, which Kubernetes
allows during a deletion. A namespace with held deletions stays in the state `Terminating`.

`OrganizationMembership` needs `spec.onRemoval` before the operator removes an active member
([PR-012](../product/requirements.md#pr-012)).

### 5.7 Recover after a restore

**Implements.** [PR-027](../product/requirements.md#pr-027)

The external IDs are only in the status, so a backup has to include it
([PR-027](../product/requirements.md#pr-027)). After a restore without the status, each resource finds its object by its key and
stops with `AlreadyExists`. The operator creates nothing.

`bk-migrate recover` then compares the resources with Buildkite. It lists the object that has the
key of each resource. After the platform team confirms the list, it sets `spec.externalID`, and the
namespaces need the permission of section 5.3 until the resources are ready. If a key changed in
Buildkite, the command lists the resource for a manual choice.

## 6. References and consent

**Implements.** [PR-014](../product/requirements.md#pr-014), [PR-015](../product/requirements.md#pr-015)

A reference names a resource, such as `clusterRef`. A cluster-scoped resource that others refer to
has this field:

```yaml
spec:
  allowedNamespaces:
    from: Selector              # None (default), All, or Selector
    selector:
      matchLabels:
        kubernetes.io/metadata.name: payments
```

* The operator checks the consent at each reconcile. If the consent ends, it stops the writes for
  the resource, and it does not change the object in Buildkite.
* A namespaced resource refers to other namespaced resources only in its own namespace.
* A field such as `clusterID` takes a raw ID instead. It works only in `rawIDs.allowedNamespaces`.
* Consent for a `Cluster` covers every kind that refers to it. The roles decide which of these kinds
  a user can write.

The Helm chart has two roles:

| Role | Kinds |
|---|---|
| `bk-operator-app-editor` | `Pipeline`, `PipelineSchedule`, `PipelineWebhookTrigger`, `PipelineTeam`, `TestSuite`, `TestSuiteTeam`, `TestSuiteWorkflow` |
| `bk-operator-platform-editor` | Every kind |

Neither role can write a status. The app team role leaves out the kinds that give access to a whole
cluster or organization, such as `AgentToken` and `ClusterMaintainer`.

### 6.1 Access of the operator

**Implements.** [PR-028](../product/requirements.md#pr-028)

| Resource | Rights | Where |
|---|---|---|
| The kinds of the project | `get`, `list`, `watch`, `update`, `patch`, and the same on their status and finalizers | The watched namespaces |
| Secrets | `get`, `create`, `update` | The watched namespaces |
| Namespaces | `get`, `list`, `watch`, for the consent labels | The Kubernetes cluster |
| Events | `create`, `patch` | The watched namespaces |
| Leases and ConfigMaps | `get`, `create`, `update` | The namespace of the operator |

* The operator cannot list or watch Secrets, so it can read only a Secret whose name it knows. It
  reads a referenced Secret at each reconcile and drift check. A changed Secret can therefore take
  one `drift.interval` to reach Buildkite.
* The operator uses only a Secret with the label `buildkite.wright.codes/use: "true"`. Otherwise a
  user who can write a resource, but not read Secrets, could send any Secret of the namespace to
  Buildkite. The operator sets the label on the Secrets that it creates.
* With `watchNamespaces`, the chart gives the rights on namespaced resources through a Role in each
  namespace. Cluster-scoped kinds always need a ClusterRole. Without the setting, a ClusterRole
  gives all of them everywhere, `get` on every Secret included. The install guide recommends the
  list.

## 7. Secrets

**Implements.** [PR-016](../product/requirements.md#pr-016), [PR-017](../product/requirements.md#pr-017)

| Case | Kinds | Behaviour |
|---|---|---|
| Buildkite returns the value once | `AgentToken`, `ClusterAgentToken`, `Portal`, `PipelineWebhookTrigger` (its URL) | The operator writes it to the Secret that the spec names. It refuses a Secret that exists and that the resource does not own. |
| Buildkite never returns the value | `ClusterSecret`, and parts of `NotificationService` and `PipelineWebhookTrigger` | The spec refers to a Secret. The operator writes the value again when the resource version of the Secret changes. |
| Buildkite returns the value on request | `TestSuite` (its API token) | The operator writes it to the Secret that the spec names. |

If a Secret with a one-time value is lost, the operator reports it. The value cannot come back, so
the user replaces the resource.

`Pipeline.spec.signing` names a KMS key from `signing.keys`, or a JWKS in a Secret of its own
namespace. The operator signs with its own cloud credentials, so a key ID in the spec would let an
app team use every key that the operator can use. An entry of `signing.keys` works only in the
namespaces that it allows. A user cannot write a key ID in a resource.

The
operator signs again when the steps, the repository, or the key changes. It compares the steps
without their signatures, and it checks separately that the signature is the one that it wrote.

## 8. Authentication

The operator starts with a Buildkite API token in a Secret. It reads the Secret again when it
changes, so a rotation needs no restart.

* The token SHOULD belong to a Buildkite user that nothing else uses, because the API allowance is
  for each user.
* The user has to be an organization administrator for the organization kinds.
* The operator refuses to manage the membership of the user of its own token, as the Terraform
  provider does.

Workload identity federation can replace the stored token later. It is a private preview for Pro and
Enterprise plans, and it needs a spike ([Q-02](../product/requirements.md#q-02)). These facts from the
[Buildkite documentation](https://buildkite.com/docs/apis/workload-identity-federation) limit it
(checked 2026-12-24):

* The page [Supported APIs and scopes](https://buildkite.com/docs/apis/workload-identity-federation/supported-endpoints)
  lists unclustered agent tokens, changes to team members, and writes to portals as not supported.
  An install that uses `AgentToken`, `TeamMember`, or `Portal` then still needs an API token. The
  spike confirms this.
* Buildkite accepts an OIDC token with a `jti` claim once. The operator therefore has to request a
  new service account token for each exchange.
* Buildkite has to reach the issuer of the Kubernetes cluster, or an administrator supplies its
  keys.

## 9. Rate budget

**Implements.** [PR-021](../product/requirements.md#pr-021), [PR-022](../product/requirements.md#pr-022)

Every call goes through one queue with three classes, in this order: recovery of a pending create,
changes of users and deletions, and drift checks. The limit for deletions in section 5.6 comes on
top.

* The budget follows the `RateLimit-*` and `RateLimit-User-*` headers of each response. It counts
  REST requests and GraphQL points separately.
* Drift checks stop at `drift.maxShare` of each window.
* After a 429, the operator waits for the reset time in the headers. It requeues the resource and
  does not block a worker.
* A pass spreads over the interval, so that a restart does not start 2,000 reads at once.

## 10. Migration

**Implements.** [PR-019](../product/requirements.md#pr-019), [PR-020](../product/requirements.md#pr-020)

[ADR-0005](../adrs/0005-migrate-from-terraform-state-in-observe-only-mode.md) gives the steps. `bk-migrate` has these rules:

* It reads `terraform show -json` from standard input, so that no copy with secrets is necessary.
* It replaces a Buildkite ID with a reference when the state has the target. Otherwise it writes a
  raw ID, and it lists the resource.
* It leaves out an attribute that is null in the state.
* It writes `archived` and `slug` as the state has them, so an archived pipeline stays archived.
* It writes a KMS key as the name of an entry in `signing.keys`, and it lists the entries that the
  install needs.
* It writes manifests in the order of the move: clusters and teams, then pipelines, then the rest.
* If the state has a `pipeline_team` for the default team of a pipeline, it writes only
  `defaultTeamRef`.
* It needs access to the Kubernetes API only to write Secrets, with the label of section 6.1. Only
  the `recover` command of section 5.7 reads Buildkite.

The platform team opens `adoption.allowedNamespaces` for a batch, and closes it after the takeover.
A resource that already has an external ID in its status keeps working.

## 11. Telemetry

**Implements.** [PR-023](../product/requirements.md#pr-023)

| Signal | Content |
|---|---|
| Metrics | Reconciles and errors for each kind, resources for each reason, held deletions, API calls and points for each class, remaining allowance, and the age of the last drift check |
| Events | One for each write to Buildkite, and one for each new reason |
| Logs | Structured, with the kind, the namespace, the name, and the external ID |

An alert on the remaining allowance and on the age of the drift check covers the main failures.

## 12. Tests

**Implements.** [PR-024](../product/requirements.md#pr-024)

The Terraform provider uses fake HTTP servers for its unit tests, and a dedicated organization for
its acceptance tests. This project does the same.

| Level | Runs | Proves |
|---|---|---|
| Unit | Each pull request | Comparison of fields, the budget, and the conversion of state |
| `envtest` with the fake API | Each pull request | The lifecycle of each kind |
| Load | Nightly | 2,000 pipelines within the default limits |
| Live organization | On `main`, nightly, and on demand | The fake API matches Buildkite |

* One fake API in the repository serves every kind. It applies the rate limits, and it can stop a
  request before or after its effect.
* Each kind passes the same cases: create, no change, drift, update, refused change, delete, orphan,
  adopt, adopt without permission, observe-only, stop during a create, missing object, lost status,
  held deletion, a GraphQL error with HTTP 200, and a 429.
* Live tests use a name prefix, and a sweeper deletes objects older than 24 hours. One run uses the
  organization at a time. A second token without administrator rights covers permission errors.
* The test organization is not on the Enterprise plan. Pipeline templates and new EventBridge,
  Datadog, OpenTelemetry, and Linear notification services have no live test. Previews have none
  until Buildkite enables them.

## 13. Licence

**Implements.** [PR-025](../product/requirements.md#pr-025)

The licence check of CI reads the Go dependencies. GraphQL queries from the Terraform provider keep
their MIT notice in `NOTICE`. Files from `bk-agent-stack-orchard` need the check of their authors
first, because that project is AGPL-3.0-or-later.

## 14. Later work

* A decision record for workload identity federation, after its spike.
* A test strategy, with the risks and the evidence for each, before the second kind starts.
* The field list of each kind, in its Go types and its generated reference page.
