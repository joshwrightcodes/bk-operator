---
status: proposed
date: 2026-12-24
approved:
owner: the maintainers
---
# bk-operator — Product requirements

## Related documents

* [Decision records](../adrs/README.md)
* [Target design](../architecture/target-design.md)
* [Glossary](../glossary.md)

## Conventions

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT", "SHOULD", "SHOULD NOT",
"RECOMMENDED", "NOT RECOMMENDED", "MAY", and "OPTIONAL" in this document are to be
interpreted as described in BCP 14 [RFC 2119] [RFC 8174] when, and only when, they appear in
all capitals, as shown here.

Every requirement below is `proposed`: it comes from the brief and the answers of the owner on
2026-12-24, or from a fact that limits them. A requirement marked "derived" is a consequence that
the owner has not stated. The status of a requirement changes to `accepted` when the owner accepts
it.

## 1. Problem and intended outcome

An organization manages about 2,000 Buildkite pipelines, with their clusters, teams, and settings,
through the Buildkite Terraform provider. The owner wants to manage them as Kubernetes resources
instead, so that a platform team and app teams can each own their part.

The intended outcome has four parts:

* Every object that the Terraform provider manages has an equivalent custom resource.
* App teams manage their pipelines in their own namespaces, and they cannot reach the objects of
  another team.
* Buildkite stays in the declared state without a person who runs a plan.
* The existing pipelines move from Terraform to the operator, and none is created again.

## 2. Actors

| Actor | Description | Access |
|---|---|---|
| Platform team | Installs the operator. Owns the clusters, the teams, and the organization settings. | Every kind, and the install settings |
| App team | Owns the pipelines of its applications. | The pipeline and Test Engine kinds, in its own namespaces |
| Buildkite | The CI service. Holds the real objects. | Not applicable |
| Terraform | Manages the objects today. | Writes to Buildkite until each object moves |

## 3. Scope

In scope:

* The 34 resources of the Terraform provider at commit
  [`9f15efd`](https://github.com/buildkite/terraform-provider-buildkite/tree/9f15efd8900bdc5f2c5ce7f9234d35f74d442a0f)
  (checked 2026-12-24). Preview features come last.
* One Buildkite organization for each install.
* A command that converts Terraform state into manifests.

Non-goals:

* Running Buildkite jobs. `agent-stack-k8s` and other stack controllers do that.
* Several organizations in one install. A second organization needs a second install.
* The list data sources of the Terraform provider, such as `pipelines` and `teams`. A resource can
  look up one object ([PR-018](#pr-018)), but no resource returns a list.
* A resource for each build or job.
* A lock between two installs that manage the same organization. Buildkite gives no place to record
  an owner that covers every kind.

## 4. Journeys

**J1: Create a pipeline.** An app team applies a `Pipeline` in its namespace. The pipeline refers to
a cluster that the platform team shared with that namespace. The pipeline appears in Buildkite, and
the resource reports `Ready`.

**J2: Someone edits Buildkite by hand.** The next drift check finds the difference. The operator
restores the declared value, and it records an event.

**J3: Delete a pipeline.** The app team deletes the resource. The operator archives the pipeline, so
its builds stay readable. With `deletionPolicy: Orphan`, the operator leaves the pipeline alone.

**J4: Move a batch from Terraform.** The platform team converts the state, and it applies the
manifests in observe-only mode. When no resource reports a difference, the team removes the objects
from Terraform without destroying them. Then it lets the operator manage them.

**J5: The operator stops during a create.** After the restart, the operator finds the object that it
created, or it stops and says why it cannot. It does not create a second one.

## 5. Requirements

### 5.1 Coverage

<a id="pr-001"></a>
**PR-001: Cover every resource of the Terraform provider.**

* Requirement: The operator MUST manage each object and setting that the 34 resources in section 3
  manage. A resource MAY become a field of another kind.
* Acceptance: The parity table in the target design names a kind or a field for each of the 34
  resources. Each row has a passing test.

<a id="pr-002"></a>
**PR-002: Keep preview features off by default.**

* Requirement: A kind that depends on a Buildkite preview MUST be off until the platform team turns
  it on.
* Acceptance: Given a default install. When a user applies a `Deployable`. Then the API server
  rejects it, because the install has no such kind.

<a id="pr-003"></a>
**PR-003: Correct drift.**

* Requirement: The operator MUST restore a declared value that changed in Buildkite. It MUST NOT
  change a value that the resource leaves out.
* Acceptance: Given a `Pipeline` that sets `description` and leaves out `color`. When a person
  changes both in Buildkite. Then the operator restores `description` and keeps the new colour.

<a id="pr-004"></a>
**PR-004: Report the state of each resource.**

* Requirement: Each resource MUST report whether its object exists, whether it matches the spec, and
  the reason when it does not.
* Acceptance: Given a token without a scope that a kind needs. When a user applies that kind. Then
  the resource reports `Synced=False`, and the message has the error that Buildkite returned.

<a id="pr-005"></a>
**PR-005: Refuse a change that needs a replacement.** (derived)

* Requirement: The operator MUST refuse a change to a field that Buildkite cannot update. It MUST
  NOT delete an object and create it again to apply a change.
* Acceptance: Given a `ClusterQueue`. When a user changes `spec.key`. Then the API server rejects
  the change and names the field.

### 5.2 Safety

<a id="pr-006"></a>
**PR-006: Never create an object twice.** (derived)

* Requirement: After an interrupted create, the operator MUST find the object that it created, or
  stop and report the doubt. It MUST NOT send a second create while the result of the first is
  unknown.
* Acceptance: Given a process that stops after Buildkite creates a pipeline and before the operator
  saves its ID. When the operator starts again. Then Buildkite has one pipeline.

<a id="pr-007"></a>
**PR-007: Observe or take over an object only with permission.**

* Requirement: The operator MUST manage an object that it did not create only when the resource
  names its external ID, and the platform team allows adoption in that namespace. The same
  permission MUST apply to an observe-only resource, also when it finds the object by name.
* Acceptance: Given a namespace without permission. When a user applies a `Pipeline` with the ID, or
  the name, of an existing pipeline, with either management policy. Then the operator changes
  nothing, the status shows no value of that pipeline, and the resource gives the reason.

<a id="pr-008"></a>
**PR-008: Give each object one owner.** (derived)

* Requirement: Two resources of an install MUST NOT manage the same object.
* Acceptance: Given a resource that owns a pipeline. When a second resource names the same ID. Then
  the first keeps the pipeline, and the second reports a conflict.

<a id="pr-009"></a>
**PR-009: Archive pipelines, and delete other objects.**

* Requirement: When a user deletes a resource, the operator MUST archive a pipeline and delete any
  other object. Two exceptions are derived from the API:
  * `Deployable` and `ReleaseResource` archive, because the provider can only archive them.
  * `Organization` and `OrganizationPipelineSettings` leave the settings as they are, because the
    settings cannot be deleted.
* Acceptance: Given a `Pipeline` that the operator manages. When a user deletes it. Then the
  pipeline is archived in Buildkite, and the resource is gone.

<a id="pr-010"></a>
**PR-010: Let each resource keep its object.**

* Requirement: Each resource MUST accept a deletion policy that leaves the Buildkite object in
  place.
* Acceptance: Given a `Team` with `deletionPolicy: Orphan`. When a user deletes it. Then the team
  stays in Buildkite, unchanged.

<a id="pr-011"></a>
**PR-011: Do not recreate an object that disappeared.** (derived)

* Requirement: When a managed object is missing from Buildkite, the operator MUST report it and wait
  for a person. Buildkite can answer "not found" when a credential loses access, so an automatic
  create could copy every pipeline.
* Acceptance: Given 100 managed pipelines. When the API answers 404 for all of them. Then the
  operator creates none, and each resource reports the missing object.

<a id="pr-012"></a>
**PR-012: Ask before the removal of an organization member.** (derived)

* Requirement: The operator MUST NOT remove an active member until the resource says what happens to
  the triggers of that member. The Terraform provider has the same rule. A removal can lose the team
  memberships and the tokens of the member, and an invitation does not restore them.
* Acceptance: Given an `OrganizationMembership` without that choice. When a user deletes it. Then
  the member stays, and the resource reports the missing choice.

<a id="pr-026"></a>
**PR-026: Limit deletions.** (derived)

* Requirement: The operator MUST limit how many objects it deletes or archives in an hour, over the
  whole install and across restarts. The platform team MUST be able to stop all deletions, and a
  user MUST be able to keep the object of a resource whose deletion waits.
* Acceptance: Given 2,000 managed pipelines and a limit of 50. When a user deletes all the
  resources. Then the operator archives 50 pipelines in the first hour, also if it restarts. When
  the user then sets the others to `Orphan`. Then no other pipeline is archived.

<a id="pr-027"></a>
**PR-027: Recover from a restore without a status.** (derived)

* Requirement: After a restore of the resources without their status, the operator MUST NOT create a
  second object. The project MUST give a way to connect the resources to their objects again.
* Acceptance: Given one managed object of each kind. When the resources are restored without a
  status. Then the operator creates nothing. After the recovery procedure, each resource has the
  external ID that it had before.

### 5.3 Teams that share an install

<a id="pr-013"></a>
**PR-013: Serve one organization.**

* Requirement: An install MUST manage one Buildkite organization, which the install settings name.
* Acceptance: No kind has a field that selects an organization or a credential.

<a id="pr-014"></a>
**PR-014: Separate the platform team and the app teams.**

* Requirement: Organization-wide kinds MUST be cluster-scoped. Kinds that belong to one application
  MUST be namespaced. The Helm chart MUST offer a separate role for each actor.
* Acceptance: Given a user with only the app team role in one namespace. When the user applies a
  `Team`, or a `Pipeline` in another namespace. Then the API server refuses.

<a id="pr-015"></a>
**PR-015: Require consent for a reference to a shared object.**

* Requirement: A namespaced resource MUST NOT use a shared object until that object names the
  namespace. By default, a field that takes a raw Buildkite ID MUST be refused, because it skips
  this check.
* A new pipeline MUST name its cluster, because Buildkite puts a pipeline without one in the default
  cluster of the organization. A signing key that the operator holds is a shared object too.
* Acceptance: Given a `Cluster` that allows only the namespace `payments`. When a `Pipeline` in
  `search` refers to it. Then the operator creates nothing, and the resource gives the reason. A new
  `Pipeline` that names no cluster is refused too.

### 5.4 Secrets

<a id="pr-016"></a>
**PR-016: Protect secret values.**

* Requirement: The operator MUST read and write secret values only through Kubernetes Secrets. A
  secret value MUST NOT appear in a spec, a status, an event, a log, a metric, or an error.
* Acceptance: A test creates one object of each kind that has a secret, with a known marker as the
  value. The marker appears only in the Secret.

<a id="pr-017"></a>
**PR-017: Save one-time values before anything else.** (derived)

* Requirement: When Buildkite returns a one-time value, the operator MUST store it in a Secret
  before it reports success. It MUST NOT overwrite a Secret that the resource does not own.
* Acceptance: Given a process that stops after it writes the Secret. When the operator starts again.
  Then the resource becomes ready with the same token, and Buildkite has one token.

<a id="pr-028"></a>
**PR-028: Give the operator only the access that it needs.** (derived)

* Requirement: The operator MUST NOT have the right to list or watch Secrets. It MUST read only a
  Secret that carries the opt-in label of the project. The platform team MUST be able to limit the
  operator to a list of namespaces.
* Acceptance: A test compares the roles of the Helm chart with the list in the target design. Given
  a Secret without the label. When a resource refers to it. Then the operator sends nothing to
  Buildkite.

### 5.5 Migration from Terraform

<a id="pr-018"></a>
**PR-018: Observe without a write.**

* Requirement: Each kind MUST support an observe-only mode. In this mode, the operator MUST NOT send
  a write to Buildkite, and it MUST report each field that differs.
* Acceptance: Given an observe-only `Pipeline` with one different field. When the operator
  reconciles it, and when a user deletes it. Then the fake API records no write, and the status had
  named the field.

<a id="pr-019"></a>
**PR-019: Convert Terraform state into manifests.**

* Requirement: The `bk-migrate` command MUST convert the 34 resources from Terraform state into
  observe-only manifests, with their external IDs and references. It MUST list each value that the
  state does not hold.
* Acceptance: Given a state that holds each of the 34 resources. When a user converts it and applies
  the result to a fake API with the same objects. Then no resource reports a difference, apart from
  the values that the command listed.

<a id="pr-020"></a>
**PR-020: Move in batches, with a way back.**

* Requirement: The platform team MUST be able to move any subset of the objects, and to return an
  object to Terraform. No step of the move may create, delete, or archive an object.
* Acceptance: The migration guide is run on the test organization in both directions. The external
  ID of each object is the same before and after.

### 5.6 Scale and operation

<a id="pr-021"></a>
**PR-021: Manage 2,000 pipelines within the API limits.**

* Requirement: With 2,000 pipelines, drift checks MUST use no more than half of each per-user
  allowance of Buildkite. By default, the operator MUST check each pipeline once in an hour.
* Acceptance: A load test with 2,000 pipelines, and a fake API that applies the default limits,
  completes a pass each hour without a 429 response. The half and the hour are proposed values
  ([Q-01](#q-01)).

<a id="pr-022"></a>
**PR-022: Put the changes of users first.** (derived)

* Requirement: A change to a resource MUST go ahead of drift checks for the API allowance.
* Acceptance: Given a drift pass in progress. When a user changes a `Pipeline`. Then the operator
  sends that change before the next drift read.

<a id="pr-023"></a>
**PR-023: Show what the operator does.**

* Requirement: The operator MUST give metrics for the reconciles, the errors, the remaining API
  allowance, and the age of the last drift check. It MUST write structured logs, and an event for
  each write to Buildkite.
* Acceptance: The user guide lists each metric, and a test checks the list against the code.

<a id="pr-024"></a>
**PR-024: State the evidence for each kind.**

* Requirement: Each kind MUST pass its tests against the fake API on each pull request. The parity
  table MUST say which kinds also ran against a real organization.
* Acceptance: The table marks pipeline templates, and the notification services that need
  Enterprise, as not tested live.

<a id="pr-025"></a>
**PR-025: Publish under the MIT licence.**

* Requirement: The project MUST be MIT licensed, and each dependency MUST allow distribution with
  it. Text or code from `bk-agent-stack-orchard`, which is AGPL-3.0-or-later, MUST NOT enter without
  the agreement of each of its authors.
* Acceptance: The licence check of CI passes. A pull request that copies a file from there names its
  authors.

## 6. Open questions

Each row is an assumption that no test or answer has confirmed.

| ID | Question | Used by | Closed by |
|---|---|---|---|
| <a id="q-01"></a>Q-01 | What do the batched reads cost for 2,000 pipelines, and which fields does the REST pipeline list return? | [PR-021](#pr-021), [ADR-0003](../adrs/0003-read-in-batches-within-one-rate-budget.md) | A spike on the test organization, before the read cache is built |
| <a id="q-02"></a>Q-02 | Can the operator use workload identity federation from Kubernetes? | Target design, section 8 | A spike, after Buildkite enables the preview |
| <a id="q-03"></a>Q-03 | Does an archived pipeline keep its name and its slug? The [Buildkite documentation](https://buildkite.com/docs/apis/rest-api/pipelines) says so for the slug, and the Terraform provider for the name (checked 2026-12-25). | [PR-007](#pr-007), [PR-009](#pr-009) | A test on the test organization |
| <a id="q-04"></a>Q-04 | Does a read return an object immediately after its create? | [PR-006](#pr-006), [ADR-0004](../adrs/0004-prove-ownership-before-a-write.md) | A test on the test organization |
| <a id="q-05"></a>Q-05 | Is `buildkite.wright.codes` the right API group? It is hard to change after a release. | Every kind | The owner, before the first release |
| <a id="q-06"></a>Q-06 | Which of the 34 resources does the current Terraform configuration use? | The order of the work | The owner |
| <a id="q-07"></a>Q-07 | Are teams available on a Pro test organization? The provider documents them as a Business and Enterprise feature. | [PR-024](#pr-024) | The owner, when the test organization exists |
| <a id="q-08"></a>Q-08 | What does a create do when the requested slug is in use? Buildkite documents a suffix such as `-1` for a derived slug only. | Target design, section 4.1 | A test on the test organization |
| <a id="q-09"></a>Q-09 | Which GraphQL errors prove that a mutation changed nothing? | [PR-006](#pr-006) | A test on the test organization |
