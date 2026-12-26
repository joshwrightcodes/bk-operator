---
status: accepted
date: 2026-12-24
approved: 2026-12-26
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
| `observe.allowedNamespaces` | The namespaces that can observe an existing object | None |
| `adoption.allowed` | For each namespace, the external IDs that it can adopt | None |
| `rawIDs.allowedNamespaces` | The namespaces that can use raw Buildkite IDs in references | None |
| `watchNamespaces` | The namespaces that the operator reads | All |
| `drift.interval` | The time between two checks of an object | 1 hour |
| `drift.detailInterval` | The time between two checks of a setting that needs its own request | 24 hours |
| `drift.maxShare` | The largest part of the API allowance for drift checks | 50% |
| `deletion.maxPerHour` | The most objects that the operator deletes or archives in an hour. `0` stops all deletions. | 50 |
| `deletion.orphanAll` | If true, every deletion leaves its Buildkite object in place | `false` |
| `signing.keys` | The KMS keys that pipelines can sign with. Each has a name, a key, and its `allowedNamespaces`. | None |
| `previews` | The preview kinds that are on | None |

These settings are Helm values, and the chart writes them to a ConfigMap. The operator reads the two
permission lists and the deletion settings again when the file changes, without a restart.
Cluster-scoped resources do not need the permissions for namespaces, because only the platform team
can write them.

The operator reads the ID of the organization at each start, and records it in a ConfigMap at the
first one. It stops if the ID is another one, or if it cannot read it ([ADR-0006](../adrs/0006-serve-one-organization-from-each-install.md)), because each
resource would then look for its object in the wrong organization. A new slug does not change the
ID, so after a rename the platform team only changes the setting.

### 2.1 Definitions

**Implements.** [PR-002](../product/requirements.md#pr-002), [PR-029](../product/requirements.md#pr-029), [PR-031](../product/requirements.md#pr-031)

When Kubernetes deletes a custom resource definition, it deletes each resource of that kind. Each
finalizer would then delete an object in Buildkite. These rules prevent it, and [ADR-0008](../adrs/0008-install-the-definitions-from-their-own-chart.md) gives the
reasons:

* The definitions have their own chart, `bk-operator-crds`. They are templates, because Helm does
  not upgrade a definition in a `crds/` directory. Each one has the annotation
  `helm.sh/resource-policy: keep`, so `helm uninstall` leaves it.
* Before each deletion in Buildkite, the operator reads the definition of the kind. If Kubernetes is
  deleting the definition, the operator handles the resource as `Orphan`. If the read fails, it
  waits.
* Both charts have the value `previews`, a list of kinds. The chart of the definitions renders a
  preview definition only if its list names the kind. The operator starts the controller only if its
  own list names the kind and the definition exists. If the definition is missing, the operator
  records an error, and the other kinds work.
* When the team removes a kind from the lists, the definition stays because of `keep`, and the
  operator stops the controller of the kind. The resources keep their finalizers, so a deleted one
  waits until the kind is on again. Helm does not update the definition until then.

| Task | Steps |
|---|---|
| Upgrade | Upgrade `bk-operator-crds`, and then `bk-operator`. A definition serves the old version until no stored resource uses it. |
| Stop using the operator | Uninstall `bk-operator`. The resources and the Buildkite objects stay. |
| Remove everything from Kubernetes | Set `deletion.orphanAll` to true. Turn on each preview kind that still has resources. Delete the definitions. When they are gone, uninstall both charts. |

If the operator is not running when the definitions are deleted, or a preview kind is off, the
resources wait on their finalizers. To continue, install the operator with `deletion.orphanAll`, and
turn on each preview kind that still has resources.

## 3. Kinds

**Implements.** [PR-001](../product/requirements.md#pr-001), [PR-002](../product/requirements.md#pr-002), [PR-009](../product/requirements.md#pr-009)

33 of the 34 Terraform resources become 30 kinds and 3 fields ([PR-001](../product/requirements.md#pr-001)).
Cluster-scoped kinds belong to the platform team ([ADR-0002](../adrs/0002-scope-kinds-by-owner-and-require-consent.md)).

| Terraform resource | Kind or field | Scope | On delete | Live test |
|---|---|---|---|---|
| `cluster` | `Cluster` | Cluster | Delete | No |
| `cluster_default_queue` | `Cluster.spec.defaultQueueRef` | — | — | No |
| `cluster_queue` | `ClusterQueue` | Namespace | Delete | No |
| `cluster_maintainer` | `ClusterMaintainer` | Namespace | Delete | No |
| `cluster_agent_token` | `ClusterAgentToken` | Namespace | Delete (revoke) | No |
| `cluster_secret` | `ClusterSecret` | Namespace | Delete | No |
| `cluster_agent_trust_policy` | `ClusterAgentTrustPolicy` | Namespace | Delete | No |
| `cluster_agent_image` | `ClusterAgentImage` | Namespace | Delete | No |
| `pipeline` | `Pipeline` | Namespace | Archive | No |
| `pipeline_webhook` | `Pipeline.spec.webhook` | — | — | No |
| `signed_pipeline_steps` | `Pipeline.spec.signing` | — | — | No |
| `pipeline_schedule` | `PipelineSchedule` | Namespace | Delete | No |
| `pipeline_webhook_trigger` | `PipelineWebhookTrigger` | Namespace | Delete | No |
| `pipeline_team` | `PipelineTeam` | Namespace | Delete | No |
| `pipeline_template` | `PipelineTemplate` | Cluster | Delete | No |
| `team` | `Team` | Cluster | Delete | No |
| `team_member` | `TeamMember` | Cluster | Delete | No |
| `organization` | `Organization` | Cluster | Leave | No |
| `organization_pipeline_settings` | `OrganizationPipelineSettings` | Cluster | Leave | No |
| `organization_banner` | `OrganizationBanner` | Cluster | Delete | No |
| `organization_rule` | `OrganizationRule` | Cluster | Delete | No |
| `organization_membership` | `OrganizationMembership` | Cluster | Delete, after a choice | No |
| `notification_service` | `NotificationService` | Cluster | Delete | No |
| `workload_identity` | `WorkloadIdentity` | Cluster | Delete | No |
| `portal` | `Portal` | Cluster | Delete | No |
| `test_suite` | `TestSuite` | Namespace | Delete | No |
| `test_suite_team` | `TestSuiteTeam` | Namespace | Delete | No |
| `test_suite_workflow` | `TestSuiteWorkflow` | Namespace | Delete | No |
| `registry` | `Registry` | Namespace | Delete | No |
| `team_registry` | `TeamRegistry` | Namespace | Delete | No |
| `cluster_cache_registry` (preview) | `ClusterCacheRegistry` | Namespace | Delete | No |
| `deployable` (preview) | `Deployable` | Namespace | Archive | No |
| `release_resource` (preview) | `ReleaseResource` | Namespace | Archive | No |

The column "Live test" gives the result against a real organization
([PR-024](../product/requirements.md#pr-024)). `Yes` means that these cases passed, where the kind has
them: create, no change, drift, update, delete, orphan, adopt, and observe-only. The fake API covers
the other cases of section 12. `Partly` means that they passed, except for the fields or the cases
that section 12.1 lists. `No` means that no test ran yet, or that section 12.1 says why none can.

Notes:

* `agent_token`, the unclustered agent token, has no kind, because it is out of scope
  ([Q-11](../product/requirements.md#q-11)).
* `Organization` and `OrganizationPipelineSettings` are settings kinds. With `OrganizationBanner`,
  each allows one resource, with the name `default`.
* The Terraform provider clears the IP allowlists when it destroys `organization`. The operator
  leaves them, because an empty allowlist opens the API to every address.
* `PipelineWebhookTrigger`, `WorkloadIdentity`, and `OrganizationRule` also depend on Buildkite
  previews (checked 2026-12-26), so they are off by default too ([PR-002](../product/requirements.md#pr-002)).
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
  ownership: Created            # or Adopted, or Observed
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
| `ObserveNotAllowed` | The namespace cannot observe existing objects | Platform team |
| `AdoptionNotAllowed` | The namespace cannot adopt this object | Platform team |
| `SecretConflict` | The Secret for a one-time value exists, and the resource does not own it | User |
| `TokenExpired` | The expiry of an agent token has passed | User |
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
* **Webhook.** `webhook.enabled: true` creates the webhook in the source repository, and `false`
  deletes it. If a user removes `spec.webhook`, the webhook is not managed any more, and it stays.
  When `repository` changes, the operator deletes the webhook of the old repository and creates one
  for the new repository. It does the same as the Terraform provider, and the webhook holds no
  state. Before the operator archives or deletes a pipeline with `enabled: true`, it deletes the
  webhook.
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
3. Claim the external ID, or the key before a create, in a table that all workers share. If another
   resource holds the claim, stop with `OwnershipConflict`. An observe-only resource claims nothing.
4. If the status has no external ID, adopt or create.
5. Compare the object with the spec, and update the object if the policy is `Full`.
6. Write the status, and wait for the next change or drift check.

The claim table is in memory, because leader election keeps one active process. The operator fills
it from the status of each resource before the workers start. The status is written before the claim
is released.

### 5.2 Create

**Implements.** [PR-006](../product/requirements.md#pr-006)

[ADR-0004](../adrs/0004-prove-ownership-before-a-write.md) gives the reasons for this sequence.

1. Search Buildkite by the key of the kind. If an object matches, stop with `AlreadyExists`. The
   message does not show the ID or the values of that object. For a kind with a one-time value, also
   check the Secret that the spec names. If it exists and does not belong to the resource (section
   7), stop with `SecretConflict`.
2. Write `status.pendingCreate` with an attempt ID and the time. The write carries the resource
   version, so a reconciler with an old copy fails here.
3. Send the create.
4. If the response has a one-time value, write the Secret. Its annotations hold the external ID and
   the attempt ID.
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

A new match has the right key and is not older than the record. The time in the record comes from
the `Date` header of the search in step 1, so the clock of the operator does not matter. The
operator checks the match also for the ID in the Secret, because a user can edit that annotation.

A person clears `CreateUncertain` with the annotation
`buildkite.wright.codes/retry-create: <attempt ID>`, after a check of Buildkite.

The key is a unique name or key where the kind has one. For a pipeline, it is the name, and also the
slug if the spec sets it. For other kinds, it is the description or the label, within the parent
object, and the API requires it. Buildkite lets these repeat, but the operator does not create a
repeat. A revoked token does not count as a match.

### 5.3 Adopt

**Implements.** [PR-007](../product/requirements.md#pr-007), [PR-008](../product/requirements.md#pr-008)

Observation and adoption have separate permissions:

| Policy | Permission | Reason without it |
|---|---|---|
| `ObserveOnly`, by ID or by key | The namespace is in `observe.allowedNamespaces` | `ObserveNotAllowed` |
| `Full`, by `spec.externalID` | `adoption.allowed` has the namespace with that external ID | `AdoptionNotAllowed` |

```yaml
observe:
  allowedNamespaces: [payments]
adoption:
  allowed:
    - namespace: payments
      externalIDs: [0193a3e8-0000-7000-8000-000000000000]
```

* The operator checks the permission before the first connection to an object that exists. Without
  the permission, the status shows nothing of the object.
* A change from `ObserveOnly` to `Full` is an adoption, so the operator checks the adoption
  permission at that moment. A change to `ObserveOnly` gives up the ownership, also for an object
  that the operator created.
* After an adoption, the platform team can remove the entry. The status records the ownership.
* A namespace that can observe can read the settings of any object of the organization, the steps of
  a pipeline included. It cannot change them.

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

An observe-only resource without `externalID` looks its object up by its key, with the permission to
observe (section 5.3). This replaces the Terraform data sources for one object. Other resources can
refer to it. However, a resource with the policy `Full` cannot have an observe-only parent in its
own namespace, and it stops with `ParentObserveOnly`. Otherwise a schedule or a team access could
change a pipeline that the namespace only observes. A cluster-scoped parent has its own consent, so
this rule leaves it out. A change to `Full` needs `externalID`, as every adoption does.

### 5.6 Delete

**Implements.** [PR-026](../product/requirements.md#pr-026), [PR-009](../product/requirements.md#pr-009), [PR-010](../product/requirements.md#pr-010), [PR-012](../product/requirements.md#pr-012)

A finalizer keeps the resource until its object is handled.

1. If `status.ownership` is `Observed`, or the policy is `ObserveOnly` or `Orphan`, or
   `deletion.orphanAll` is true, or Kubernetes is deleting the definition, remove the finalizer.
2. If other resources refer to this one, wait with `DeletionBlocked`. A resource without consent and
   without an external ID does not count, so an app team cannot block the platform team.
   `Cluster.spec.defaultQueueRef` does not count either, because the queue already refers to the
   cluster.
3. If the limit of the hour is used up, wait with `DeletionHeld`.
4. Archive or delete the object in `status.externalID`. A 404 counts as done.
5. Remove the finalizer.

Because of step 2, the schedules of a pipeline go before the operator archives it. This matters
because the API refuses changes to an archived pipeline. If a namespace is deleted, all its
resources go, so nothing stays blocked.

Step 1 uses the ownership in the status, because the adoption check of section 5.3 does not run for
a deleted resource. Otherwise a user who can only observe an object could change the policy to
`Full`, delete the resource, and so archive the object.

If `status.pendingCreate` is present, the operator resolves it first. It never deletes an object
that it cannot prove it created or adopted.

`deletion.maxPerHour` protects against a bad GitOps prune or a deleted namespace ([PR-026](../product/requirements.md#pr-026)). The
count is in a ConfigMap, so a restart does not reset it. The first held deletion records an event
and raises a metric. [ADR-0007](../adrs/0007-archive-or-delete-by-default-within-a-limit.md) gives the reasons. To stop the damage, the platform team sets the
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
key of each resource. After the platform team confirms the list, it writes the entries for
`adoption.allowed`, and it sets `spec.externalID`. The platform team removes the entries when the
resources are ready. If a key changed in Buildkite, the command lists the resource for a manual
choice.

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
cluster or organization, such as `ClusterAgentToken` and `ClusterMaintainer`.

### 6.1 Access of the operator

**Implements.** [PR-028](../product/requirements.md#pr-028)

| Resource | Rights | Where |
|---|---|---|
| The kinds of the project | `get`, `list`, `watch`, `update`, `patch`, and the same on their status and finalizers | The watched namespaces |
| Secrets | `get`, `create`, `update` | The watched namespaces, and the namespace of the operator |
| Namespaces | `get`, `list`, `watch`, for the consent labels | The Kubernetes cluster |
| Custom resource definitions of the project | `get` | The Kubernetes cluster |
| Events | `create`, `patch` | The watched namespaces, and `default` for the cluster-scoped kinds |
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
| Buildkite returns the value once | `ClusterAgentToken`, `Portal`, `PipelineWebhookTrigger` (its URL) | The operator writes it to the Secret that the spec names. It refuses a Secret that exists and that does not belong to the resource. |
| Buildkite never returns the value | `ClusterSecret`, and parts of `NotificationService` and `PipelineWebhookTrigger` | The spec refers to a Secret. The operator writes the value again when the resource version of the Secret changes. |
| Buildkite returns the value on request | `TestSuite` (its API token) | The operator writes it to the Secret that the spec names. |

The operator marks each Secret that it writes with the annotation
`buildkite.wright.codes/external-id`. A Secret belongs to a resource in two cases:

* The annotation is the same as `status.externalID`.
* The annotation `buildkite.wright.codes/attempt-id` is the same as the attempt ID in
  `status.pendingCreate`.

An owner reference is not the mark, because it holds the UID of a resource, and a restore changes
the UID. These rules follow:

* `bk-migrate` writes the external ID on each Secret, so the Secret of a migrated token belongs to
  its resource after the adoption, and the token can rotate. The same is true after a restore, when
  the resource has its external ID again.
* For a token that a user adopts by hand, the user puts the label and the annotation on the Secret.
  If the Secret does not exist, the operator reports it, and the next rotation creates it.
* A user who can edit Secrets can edit the annotation, but that user can also replace the value. The
  operator therefore never takes an external ID from the annotation alone (section 5.2).
* When the operator deletes the object, it adds an owner reference to the Secret before it removes
  the finalizer, and Kubernetes then deletes the Secret. It does this only if the Secret belongs to
  the resource. If the object stays in Buildkite, the Secret stays too.

If a Secret with a one-time value is lost, the operator reports it. The value cannot come back, so
the user replaces the resource.

`Pipeline.spec.signing` names a KMS key from `signing.keys`, or a JWKS in a Secret of its own
namespace. The operator signs with its own cloud credentials, so a key ID in the spec would let an
app team use every key that the operator can use. An entry of `signing.keys` works only in the
namespaces that it allows. A user cannot write a key ID in a resource.

The operator signs again when the steps, the repository, or the key changes. It compares the steps
without their signatures, and it checks separately that the signature is the one that it wrote.

### 7.1 Token rotation

**Implements.** [PR-032](../product/requirements.md#pr-032)

`ClusterAgentToken` has an optional rotation policy. [ADR-0009](../adrs/0009-rotate-cluster-tokens-in-place-with-an-overlap.md) gives the reasons.

```yaml
spec:
  rotation:
    validFor: 2160h             # the life of each token, 24h or more
    renewBefore: 336h           # the time before the expiry when the next token is created
    gracePeriod: 24h            # how long the old token stays valid after the Secret changes
```

A CEL rule requires `gracePeriod` < `renewBefore` < `validFor`. It also refuses a policy together
with `expiresAt` or with `ObserveOnly`. A change of the policy applies to the next token, because
Buildkite cannot change the expiry of a token ([Buildkite documentation](https://buildkite.com/docs/apis/rest-api/clusters/agent-tokens), checked 2026-12-25).

A token is due at `renewBefore` ahead of its expiry, or ahead of the end of `validFor` from its
`created_at`, whichever is first. A token without an expiry, or with a long one, therefore gets the
policy too. When a token is due, the operator does these steps:

1. Do steps 1 to 3 of section 5.2, with the expiry of the new token. The search ignores the tokens
   whose IDs are in the status. The Secret has to belong to the resource (section 7), or not exist.
2. Write the new value to the same key of the Secret, with the new external ID and the attempt ID in
   its annotations.
3. In one write of the status, set `externalID` to the new token, move the old one to
   `status.retiringTokens` with the time of its revocation, and remove `pendingCreate`.
4. At that time, revoke the old token, and remove it from the list. A 404 counts as done.

If the operator stops, it continues from the status and the annotation, as in section 5.2. If the
new value is lost, it stops with `CreateUncertain`. The current token stays valid, so the resource
stays `Ready=True` until the expiry, with `Synced=False`. A person revokes the lost token and clears
the state.

* The revocation counts in `deletion.maxPerHour`. If it is held, the resource reports
  `DeletionHeld`. The old token still ends at its expiry, if it has one.
* It revokes the token only, not the access of its agents. Buildkite keeps connected agents, and it
  refuses new ones ([Buildkite documentation](https://buildkite.com/docs/agent/self-hosted/tokens), checked 2026-12-25).
* Each consumer has to read the Secret again within the grace period. A mounted Secret does this
  alone. A program that read the value once needs a restart before it registers again.
* A deleted resource also revokes the tokens in `status.retiringTokens`. With `Orphan`, all stay.
* A token that a person revoked in Buildkite reports `ExternalObjectMissing`, and it is not rotated.

Without a policy, a token with `expiresAt` reports `Ready=False` with `TokenExpired` after its
expiry, not `ExternalObjectMissing`. To replace it with an overlap, a user
creates a second resource with another name, description, and Secret. The user points each consumer
to the new Secret, and then deletes the first resource.

A metric gives the time until the expiry of each token, and an event records each rotation.

## 8. Authentication

**Implements.** [PR-030](../product/requirements.md#pr-030)

The operator starts with a Buildkite API token in a Secret, which the chart mounts as a file. It
reads the file again when it changes, so a rotation needs no restart and no right to watch Secrets.
The mount does not use `subPath`, because the kubelet never refreshes such a file.

* The token SHOULD belong to a Buildkite user that nothing else uses, because the API allowance is
  for each user.
* The token needs the scope `read_organizations` in each install, because the operator reads the ID
  of the organization at the start (section 2). The reference page of each kind lists its other
  scopes.
* The user has to be an organization administrator for the organization kinds.
* The operator refuses to manage the membership of the user of its own token, as the Terraform
  provider does.

Workload identity federation can replace the stored token later. It is a private preview for Pro and
Enterprise plans, and it needs a spike ([Q-02](../product/requirements.md#q-02)). These facts from the
[Buildkite documentation](https://buildkite.com/docs/apis/workload-identity-federation) limit it
(checked 2026-12-24):

* The page [Supported APIs and scopes](https://buildkite.com/docs/apis/workload-identity-federation/supported-endpoints) lists changes to team members and writes to portals as not
  supported. An install that uses `TeamMember` or `Portal` then still needs an API token. The spike
  confirms this.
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
* Drift checks never pass their share. If a pass does not fit in the interval, it takes longer, and
  the age of the last drift check shows it.
* A pass spreads over the interval, so that a restart does not start 2,000 reads at once.

## 10. Migration

**Implements.** [PR-019](../product/requirements.md#pr-019), [PR-020](../product/requirements.md#pr-020)

[ADR-0005](../adrs/0005-migrate-from-terraform-state-in-observe-only-mode.md) gives the steps. `bk-migrate` has these rules:

* It reads `terraform show -json` from standard input, so that no copy with secrets is necessary.
* It replaces a Buildkite ID with a reference when the state has the target. Otherwise it writes a
  raw ID, and it lists the resource.
* It lists each `agent_token` as not supported, and leaves it in Terraform. It writes no manifest
  and no Secret for it.
* It leaves out an attribute that is null in the state.
* It writes `archived` and `slug` as the state has them, so an archived pipeline stays archived.
* It writes a KMS key as the name of an entry in `signing.keys`, and it lists the entries that the
  install needs.
* It writes manifests in the order of the move: clusters and teams, then pipelines, then the rest.
* If the state has a `pipeline_team` for the default team of a pipeline, it writes only
  `defaultTeamRef`.
* It needs access to the Kubernetes API only to write Secrets, with the label of section 6.1 and the
  external ID of section 7. Only the `recover` command of section 5.7 reads Buildkite.

`bk-migrate` also writes the `observe.allowedNamespaces` and `adoption.allowed` entries of a batch.
The platform team adds the first before the comparison, and the second before the takeover. It
removes both after the takeover. A resource that the operator already manages keeps working.

## 11. Telemetry

**Implements.** [PR-023](../product/requirements.md#pr-023)

All telemetry goes through OpenTelemetry (OTLP), and the standard `OTEL_*` settings configure it.
The operator serves no Prometheus endpoint.

| Signal | Content |
|---|---|
| Metrics | Reconciles and errors for each kind, resources for each reason, held deletions, API calls and points for each class, remaining allowance, the age of the last drift check, and the time until each token expires |
| Traces | One for each reconcile, with a span for the wait in the rate budget and one for each Buildkite request |
| Events | One for each write to Buildkite, and one for each new reason |
| Logs | Structured, with the kind, the namespace, the name, the external ID, and the ID of the trace |

controller-runtime records its metrics in a Prometheus registry, and by default it serves them on
`/metrics`. The operator turns that server off. The OpenTelemetry bridge for Prometheus reads the
registry and exports it through OTLP. A bridge for `logr` sends the logs, and the operator also
writes them to standard error, so `kubectl logs` works.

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
  adopt, adopt without permission, two resources for one object, observe-only, a change from
  observe-only to `Full` with a deletion at once, stop during a create, missing object, lost status,
  held deletion, a rotation that stops after each step, a GraphQL error with HTTP 200, and a 429.
* Live tests use a name prefix, and a sweeper deletes objects older than 24 hours. One run uses the
  organization at a time. A second token without administrator rights covers permission errors.
* The API limits are the same on every plan. The test organization can answer [Q-01](../product/requirements.md#q-01) after the owner
  turns on Teams, because the cost of a read depends on the teams of a pipeline.

### 12.1 Limits of the test organization

The test organization is on the Free plan ([Q-07](../product/requirements.md#q-07)). These gaps come
from the [pricing](https://buildkite.com/pricing) and [limits](https://buildkite.com/docs/platform/limits)
pages of Buildkite, and from the documentation of the Terraform provider (checked 2026-12-26):

| Kind or field | Limit | Live test |
|---|---|---|
| `Cluster` | One cluster. Buildkite deletes the default cluster only after an administrator [clears the default](https://buildkite.com/docs/pipelines/security/clusters/manage). | All cases, in a run of its own that clears the default first |
| `Team`, `TeamMember`, `PipelineTeam`, `TestSuiteTeam`, `TeamRegistry` | Teams is off | After the owner turns on Teams |
| `Pipeline.spec.signing` | Pro or Enterprise | None |
| `TestSuiteWorkflow` | Pro or Enterprise | None |
| `PipelineTemplate`, `OrganizationBanner` | Enterprise | None |
| `NotificationService` for EventBridge, Datadog, OpenTelemetry, and Linear | Enterprise | None. Webhook and Slack work on every plan. |
| `Organization`, for the [API allowlist](https://buildkite.com/docs/apis/managing-api-tokens) and the revocation of inactive tokens | Enterprise | None for these fields |
| `TestSuite`, for the [test states](https://buildkite.com/docs/test-engine/test-suites/test-state-and-quarantine) | Pro or Enterprise | None for these fields |
| `ClusterQueue`, for hosted agents on ARM64 or macOS | Pro or Enterprise | None for these shapes |
| `OrganizationRule`, `PipelineWebhookTrigger` | Public preview, for [rules](https://buildkite.com/docs/pipelines/security/clusters/rules) and [pipeline triggers](https://buildkite.com/docs/apis/webhooks/incoming/pipeline-triggers) | All cases |
| `WorkloadIdentity` | [Private preview](https://buildkite.com/docs/apis/workload-identity-federation), on Pro or Enterprise | None |
| `ClusterCacheRegistry`, `Deployable`, `ReleaseResource` | Previews that Buildkite enables | None until then |

* The run of `Cluster` comes first. It clears the default, deletes the cluster, and lets the
  operator create it again. The other kinds that need a cluster use the one that this run leaves.
  Their tests run one at a time, and each one removes its objects.
* The create of a `Pipeline` is different without Teams (section 4.1), so it needs one live run in
  each state. Buildkite turns Teams off only after somebody [deletes all teams](https://buildkite.com/docs/platform/team-management/permissions).
* The API allowlist is the field where a wrong answer of the fake API costs most, because an empty
  allowlist opens the API to every address. The operator never clears it on a deletion (section 3).
* The fake API covers each gap. Its answers for these kinds come from the documentation and from the
  provider, so a mistake there stays hidden until a live test.
* Buildkite has a 30-day trial. One trial can cover the kinds that need a paid plan, if it includes
  them ([Q-10](../product/requirements.md#q-10)). It starts when those kinds are ready.

## 13. Licence

**Implements.** [PR-025](../product/requirements.md#pr-025)

The licence check of CI reads the Go dependencies. GraphQL queries from the Terraform provider keep
their MIT notice in `NOTICE`. Files from `bk-agent-stack-orchard` need the check of their authors
first, because that project is AGPL-3.0-or-later.

## 14. Later work

* A decision record for workload identity federation, after its spike.
* A test strategy, with the risks and the evidence for each, before the second kind starts.
* The field list of each kind, in its Go types and its generated reference page.
