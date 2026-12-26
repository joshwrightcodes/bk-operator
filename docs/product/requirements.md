---
status: accepted
date: 2026-12-24
approved: 2026-12-26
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

Each requirement has a source and a status:

* The source is a statement of the owner, or the word "derived" with the fact or the requirement
  that leads to it. The owner has not stated a derived requirement.
* The status is `proposed`, `accepted`, or `out of scope`. Only the owner accepts a requirement.

The sources name these statements: the brief (2026-12-24), the numbered answers to the interview
(2026-12-24), the review of the first pull request (2026-12-25), and the answers in [section 6.1](#61-answered-questions)
(2026-12-26).

`UNKNOWN` shows a value that no source gives yet, with its owner and its trigger.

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

These measures show if the outcome is reached. The owner of each unknown value is the platform team.

| Outcome | Today | Target | Evidence |
|---|---|---|---|
| Share of the objects in Terraform state that moved, without `agent_token` | 0% | 100% | The state, and the count of resources with the policy `Full` |
| Objects that the move created again, or lost | Not applicable | 0 | The external IDs before and after each batch |
| Time that drift stays in Buildkite | `UNKNOWN`, until the team measures the time between two Terraform plans | Two hours or less for 95% of the changes | The age of the last drift check |
| Terraform plans for Buildkite that a person runs in a week, without `agent_token` | `UNKNOWN`, until the team counts them before the first batch | 0 | The run history of Terraform |
| Pipeline changes that wait for the platform team | `UNKNOWN`, until the team counts them before the first batch | 0, after the namespace has its access | The pull requests of the platform team |

The horizon has three milestones: the first complete kind, the first batch on the test organization,
and the last batch of the real organization. Their dates are `UNKNOWN`. The owner sets them when the
test organization exists.

## 2. Actors

| Actor | Description | Access |
|---|---|---|
| Platform team | Installs the operator. Owns the clusters, the teams, and the organization settings. | Every kind, and the install settings |
| App team | Owns the pipelines of its applications. | The pipeline and Test Engine kinds, in its own namespaces |
| Buildkite | The CI service. Holds the real objects. | Not applicable |
| Terraform | Manages the objects today. | Writes to Buildkite until each object moves |

## 3. Scope

In scope:

* 33 of the 34 resources of the Terraform provider at commit
  [`9f15efd`](https://github.com/buildkite/terraform-provider-buildkite/tree/9f15efd8900bdc5f2c5ce7f9234d35f74d442a0f)
  (checked 2026-12-24). `agent_token` is a non-goal. Preview features come last.
* One Buildkite organization for each install.
* A command that converts Terraform state into manifests.

Non-goals:

* Running Buildkite jobs. `agent-stack-k8s` and other stack controllers do that.
* Several organizations in one install. A second organization needs a second install.
* The list data sources of the Terraform provider, such as `pipelines` and `teams`. A resource can
  look up one object ([PR-018](#pr-018)), but no resource returns a list.
* A resource for each build or job.
* Unclustered agent tokens, which are the resource `agent_token` of the Terraform provider. The
  operator supports the tokens of a cluster only ([Q-11](#q-11)). An `agent_token` stays in
  Terraform.
* A lock between two installs that manage the same organization. Buildkite gives no place to record
  an owner that covers every kind.

## 4. Journeys

**J1: Create a pipeline.** An app team applies a `Pipeline` in its namespace. The pipeline refers to
a cluster that the platform team shared with that namespace. The pipeline appears in Buildkite, and
the resource reports `Ready`. There are three main failures, and each one gives its reason in the
resource:

* The cluster is not shared with the namespace. The app team asks the platform team, and the
  pipeline appears after the platform team shares the cluster. The app team does not apply it again.
* The name is in use. The app team selects another name, or asks for permission to adopt.
* The cluster, or the team, does not exist yet. The resource waits for it.

**J2: Someone edits Buildkite by hand.** The next drift check finds the difference. The operator
restores the declared value, and it records an event.

**J3: Delete a pipeline.** The app team deletes the resource. The operator archives the pipeline, so
its builds stay readable. With `deletionPolicy: Orphan`, the operator leaves the pipeline alone.

**J4: Move a batch from Terraform.** The platform team converts the state, and it applies the
manifests in observe-only mode. When no resource reports a difference, the team removes the objects
from Terraform without destroying them. Then it lets the operator manage them.

**J5: The operator stops during a create.** After the restart, the operator finds the object that it
created, or it stops and says why it cannot. It does not create a second one.

**J6: Install, upgrade, and uninstall.** The platform team installs the definitions, and then the
operator with the credential. An upgrade changes nothing in Buildkite. To uninstall, the platform
team removes the operator, and Buildkite keeps every object.

**J7: Share a cluster, and withdraw it.** The platform team adds a namespace to a `Cluster`. Later
it removes the namespace. The pipelines of that namespace stay in the cluster, the operator stops
its writes for them, and each resource gives the reason. The platform team then moves or archives
them.

**J8: Replace the Buildkite API token.** The platform team creates a second token and changes the
Secret. The operator uses the new token without a restart. The metrics show no refused request, and
the team revokes the old token.

**J9: Recover after a restore.** The platform team restores the resources into a new Kubernetes
cluster, without their status. No resource creates an object. The team runs the recovery command,
checks its list, and confirms it. Each resource then manages the object that it had before.

**J10: Rotate an agent token.** The platform team sets a rotation policy on a `ClusterAgentToken`.
Before the token expires, the operator creates a new one and puts it in the same Secret. Agents that
start later use the new token. After the grace period, the operator revokes the old one. If the
operator cannot create the new token, the old token stays valid, and the resource gives the reason.

## 5. Requirements

### 5.1 Coverage

<a id="pr-001"></a>
**PR-001: Cover the resources of the Terraform provider.**

* Requirement: The operator MUST manage each object and setting that the 33 resources in section 3
  manage. A resource MAY become a field of another kind.
* Source: the brief, answer 6, and the answer to [Q-11](#q-11). Status: `accepted`.
* Acceptance: The parity table in the target design names a kind or a field for each of the 33
  resources. Each row has a passing test.

<a id="pr-002"></a>
**PR-002: Keep preview features off by default.**

* Requirement: A kind that depends on a Buildkite preview MUST be off until the platform team turns
  it on. When the platform team turns it off again, its resources and their objects MUST stay.
* Source: answer 6 for the order of the work; derived for the switch, because a preview can change.
  Status: `accepted`.
* Acceptance: Given a default install. When a user applies a `Deployable`. Then the API server
  rejects it, because the install has no such kind. Given an install with that preview and one
  `Deployable`. When the platform team turns the preview off. Then the resource and its object in
  Buildkite are still there.

<a id="pr-003"></a>
**PR-003: Correct drift.**

* Requirement: The operator MUST restore a declared value that changed in Buildkite. It MUST NOT
  change a value that the resource leaves out.
* Source: the brief. Status: `accepted`.
* Acceptance: Given a `Pipeline` that sets `description` and leaves out `color`. When a person
  changes both in Buildkite. Then the operator restores `description` and keeps the new colour.

<a id="pr-004"></a>
**PR-004: Report the state of each resource.**

* Requirement: Each resource MUST report whether its object exists, whether it matches the spec, and
  the reason when it does not.
* Source: derived from the brief: a Terraform plan shows this today. Status: `accepted`.
* Acceptance: Given a token without a scope that a kind needs. When a user applies that kind. Then
  the resource reports `Synced=False`, and the message has the error that Buildkite returned.

<a id="pr-005"></a>
**PR-005: Refuse a change that needs a replacement.**

* Requirement: The operator MUST refuse a change to a field that Buildkite cannot update. It MUST
  NOT delete an object and create it again to apply a change. The webhook of a pipeline is the only
  exception, because it holds no state. A rotation ([PR-032](#pr-032)) is not a change of this type.
* Source: derived from [PR-006](#pr-006) and [PR-009](#pr-009): a replacement loses the builds or the token of an
  object. Status: `accepted`.
* Acceptance: Given a `ClusterQueue`. When a user changes `spec.key`. Then the API server rejects
  the change and names the field.

### 5.2 Safety

<a id="pr-006"></a>
**PR-006: Never create an object twice.**

* Requirement: After an interrupted create, the operator MUST find the object that it created, or
  stop and report the doubt. It MUST NOT send a second create while the result of the first is
  unknown.
* Source: derived from the Buildkite API, which has no idempotency key. Status: `accepted`.
* Acceptance: Given a process that stops after Buildkite creates a pipeline and before the operator
  saves its ID. When the operator starts again. Then Buildkite has one pipeline.

<a id="pr-007"></a>
**PR-007: Observe or take over an object only with permission.**

* Requirement: The operator MUST manage an object that it did not create only when the resource
  names its external ID, and the platform team allows that namespace to adopt that object.
  Permission to observe MUST be separate, and it MUST NOT allow adoption. A change from observe-only
  to full management is an adoption.
* Source: answers 2 and 4; the review for the separate permissions. Status: `accepted`.
* Acceptance: Given a namespace without permission. When a user applies a `Pipeline` with the ID, or
  the name, of an existing pipeline, with either management policy. Then the operator changes
  nothing, the status shows no value of that pipeline, and the resource gives the reason. Given a
  namespace that can observe, and can adopt pipeline A. When a user changes an observe-only resource
  of pipeline B to full management, also if the user deletes the resource at once. Then the operator
  changes nothing.

<a id="pr-008"></a>
**PR-008: Give each object one owner.**

* Requirement: Two resources of an install MUST NOT manage the same object.
* Source: derived from answer 2: two teams can name one object. Status: `accepted`.
* Acceptance: Given a resource that owns a pipeline. When a second resource names the same ID. Then
  the first keeps the pipeline, and the second reports a conflict. The result is the same when a
  user applies both at the same time.

<a id="pr-009"></a>
**PR-009: Archive pipelines, and delete other objects.**

* Requirement: When a user deletes a resource, the operator MUST archive a pipeline and delete any
  other object. Two exceptions are derived from the API:
  * `Deployable` and `ReleaseResource` archive, because the provider can only archive them.
  * `Organization` and `OrganizationPipelineSettings` leave the settings as they are, because the
    settings cannot be deleted.
* Source: answer 5; derived from the API for the two exceptions. Status: `accepted`.
* Acceptance: Given a `Pipeline` that the operator manages. When a user deletes it. Then the
  pipeline is archived in Buildkite, and the resource is gone. When the user deletes a `Team`, then
  the team is gone from Buildkite. When the user deletes an `Organization`, then each setting has
  the value that it had before.

<a id="pr-010"></a>
**PR-010: Let each resource keep its object.**

* Requirement: Each resource MUST accept a deletion policy that leaves the Buildkite object in
  place.
* Source: answer 5. Status: `accepted`.
* Acceptance: Given a `Team` with `deletionPolicy: Orphan`. When a user deletes it. Then the team
  stays in Buildkite, unchanged.

<a id="pr-011"></a>
**PR-011: Do not recreate an object that disappeared.**

* Requirement: When a managed object is missing from Buildkite, the operator MUST report it and wait
  for a person. Buildkite can answer "not found" when a credential loses access, so an automatic
  create could copy every pipeline.
* Source: derived from the 404 that Buildkite documents for a token without access. Status:
  `accepted`.
* Acceptance: Given 100 managed pipelines. When the API answers 404 for all of them. Then the
  operator creates none, and each resource reports the missing object.

<a id="pr-012"></a>
**PR-012: Ask before the removal of an organization member.**

* Requirement: The operator MUST NOT remove an active member until the resource says what happens to
  the triggers of that member. A removal can lose the team memberships and the tokens of the member,
  and an invitation does not restore them.
* Source: derived from the Terraform provider, which has the same rule. Status: `accepted`.
* Acceptance: Given an `OrganizationMembership` without that choice. When a user deletes it. Then
  the member stays, and the resource reports the missing choice.

<a id="pr-026"></a>
**PR-026: Limit deletions.**

* Requirement: The operator MUST limit how many objects it deletes or archives in an hour, over the
  whole install and across restarts. The platform team MUST be able to stop all deletions, and a
  user MUST be able to keep the object of a resource whose deletion waits.
* Source: derived from answer 4: one bad change can reach 2,000 pipelines. Status: `accepted`.
* Acceptance: Given 2,000 managed pipelines and a limit of 50. When a user deletes all the
  resources. Then the operator archives 50 pipelines in the first hour, also if it restarts. When
  the user then sets the others to `Orphan`. Then no other pipeline is archived. Given a limit of 0.
  When a user deletes a `Pipeline`. Then the operator archives nothing.

<a id="pr-027"></a>
**PR-027: Recover from a restore without a status.**

* Requirement: After a restore of the resources without their status, the operator MUST NOT create a
  second object. The project MUST give a way to connect the resources to their objects again.
* Source: derived from [ADR-0004](../adrs/0004-prove-ownership-before-a-write.md), which keeps the external ID in the status. Status: `accepted`.
* Acceptance: Given one managed object of each kind. When the resources are restored without a
  status. Then the operator creates nothing. After the recovery procedure, each resource has the
  external ID that it had before.

<a id="pr-029"></a>
**PR-029: Keep the objects when a definition goes away.**

* Requirement: An uninstall, an upgrade, or the removal of a custom resource definition MUST NOT
  delete or archive an object in Buildkite.
* Source: the review. Status: `accepted`.
* Acceptance: Given one managed object of each kind. When the platform team uninstalls the charts,
  and when it deletes a definition while the operator runs. Then the fake API records no write.

### 5.3 Teams that share an install

<a id="pr-013"></a>
**PR-013: Serve one organization.**

* Requirement: An install MUST manage one Buildkite organization, which the install settings name.
* Source: answer 3. Status: `accepted`.
* Acceptance: No kind has a field that selects an organization or a credential.

<a id="pr-014"></a>
**PR-014: Separate the platform team and the app teams.**

* Requirement: Organization-wide kinds MUST be cluster-scoped. Kinds that belong to one application
  MUST be namespaced. The Helm chart MUST offer a separate role for each actor.
* Source: answer 2. Status: `accepted`.
* Acceptance: Given a user with only the app team role in one namespace. When the user applies a
  `Team`, or a `Pipeline` in another namespace. Then the API server refuses.

<a id="pr-015"></a>
**PR-015: Require consent for a reference to a shared object.**

* Requirement: A namespaced resource MUST NOT use a shared object until that object names the
  namespace. A signing key that the operator holds is a shared object too. By default, a field that
  takes a raw Buildkite ID MUST be refused, because it skips this check. A new pipeline MUST name
  its cluster, because Buildkite puts a pipeline without one in the default cluster of the
  organization.
* Source: derived from answer 2: one credential serves every namespace. Status: `accepted`.
* Acceptance: Given a `Cluster` and a signing key that allow only the namespace `payments`. When a
  `Pipeline` in `search` refers to either of them. Then the operator creates nothing, and the
  resource gives the reason. A new `Pipeline` that names no cluster, or that gives a raw cluster ID
  in a namespace without that permission, is refused too.

### 5.4 Secrets

<a id="pr-016"></a>
**PR-016: Protect secret values.**

* Requirement: The operator MUST read and write secret values only through Kubernetes Secrets. A
  secret value MUST NOT appear in a spec, a status, an event, a log, a metric, or an error.
* Source: derived from the secret values that some of the Terraform resources hold. Status:
  `accepted`.
* Acceptance: A test creates one object of each kind that has a secret, with a known marker as the
  value. The marker appears only in the Secret.

<a id="pr-017"></a>
**PR-017: Save one-time values before anything else.**

* Requirement: When Buildkite returns a one-time value, the operator MUST store it in a Secret
  before it reports success. It MUST NOT overwrite or delete a Secret that does not belong to the
  resource.
* Source: derived from the Buildkite API, which returns these values once. Status: `accepted`.
* Acceptance: Given a process that stops after it writes the Secret. When the operator starts again.
  Then the resource becomes ready with the same token, and Buildkite has one token. Given a Secret
  that another owner created. When a resource names it for its token. Then the Secret stays as it
  is, and Buildkite has no new token. Given a resource that has its Secret. When a user changes the
  Secret name in the spec to a Secret of another owner, and deletes the resource. Then the Secret of
  the other owner is still there.

<a id="pr-028"></a>
**PR-028: Give the operator only the access that it needs.**

* Requirement: The operator MUST NOT have the right to list or watch Secrets. It MUST read only a
  Secret that carries the opt-in label of the project. The platform team MUST be able to limit the
  operator to a list of namespaces.
* Source: derived from answer 2: the operator can reach the namespaces of every team. Status:
  `accepted`.
* Acceptance: A test compares the roles of the Helm chart with the list in the target design. Given
  a Secret without the label. When a resource refers to it. Then the operator sends nothing to
  Buildkite. Given an install with a list of namespaces. When the operator uses its account to read
  a Secret in another namespace. Then the API server refuses.

<a id="pr-030"></a>
**PR-030: Replace the Buildkite credential without a restart.**

* Requirement: The operator MUST use a new API token after the platform team changes its Secret,
  without a restart. The change MUST NOT delete, archive, or create an object.
* Source: the review. Status: `accepted`.
* Acceptance: Given a running operator. When the platform team replaces the token, and the old one
  is revoked 5 minutes later. Then the operator sends each later request with the new token, and no
  request is refused.

<a id="pr-032"></a>
**PR-032: Rotate the token of a cluster.**

* Requirement: A `ClusterAgentToken` MUST accept a rotation policy. With it, the operator MUST
  create the next token before the current one expires, and write it to the same Secret. It MUST
  keep the old token valid for the grace period of the policy, and then revoke it. Without a policy,
  the operator MUST NOT rotate a token.
* Source: the decision of the owner on token rotation (2026-12-25). Status: `accepted`.
* Acceptance: Given a token with a rotation policy. When its renewal time comes. Then the Secret has
  a new value, and both tokens are valid until the end of the grace period. After it, only the new
  token is valid. The result is the same when the operator stops after any step, or the resource
  reports `CreateUncertain` and the old token is still valid.

### 5.5 Migration from Terraform

<a id="pr-018"></a>
**PR-018: Observe without a write.**

* Requirement: Each kind MUST support an observe-only mode. In this mode, the operator MUST NOT send
  a write to Buildkite, and it MUST report each field that differs.
* Source: derived from answer 4: the migration needs a comparison without a write. Status:
  `accepted`.
* Acceptance: Given an observe-only `Pipeline` with one different field. When the operator
  reconciles it, and when a user deletes it. Then the fake API records no write, and the status had
  named the field.

<a id="pr-019"></a>
**PR-019: Convert Terraform state into manifests.**

* Requirement: The `bk-migrate` command MUST convert the 33 resources from Terraform state into
  observe-only manifests, with their external IDs and references. It MUST list each value that the
  state does not hold. It MUST list each `agent_token` as not supported, and leave it in Terraform.
* Source: answer 4, and the answer to [Q-11](#q-11) for `agent_token`. Status: `accepted`.
* Acceptance: Given a state that holds each of the 33 resources, and an `agent_token`. When a user
  converts it and applies the result to a fake API with the same objects. Then no resource reports a
  difference, apart from the values that the command listed. The command lists the `agent_token` as
  not supported, and it writes neither a manifest nor a Secret for it.

<a id="pr-020"></a>
**PR-020: Move in batches, with a way back.**

* Requirement: The platform team MUST be able to move any subset of the objects, and to return an
  object to Terraform. No step of the move may create, delete, or archive an object.
* Source: answer 4 for the move; derived for the way back. Status: `accepted`.
* Acceptance: The migration guide is run on the test organization in both directions. The external
  ID of each object is the same before and after.

### 5.6 Scale and operation

<a id="pr-021"></a>
**PR-021: Manage 2,000 pipelines within the API limits.**

* Requirement: With 2,000 pipelines, drift checks MUST use no more than half of each per-user
  allowance of Buildkite. By default, the operator MUST check each pipeline once in an hour.
* Source: answer 4 for the scale; derived for the share and the interval. Status: `accepted`.
* Acceptance: A load test with 2,000 pipelines, and a fake API that applies the default limits,
  completes a pass each hour without a 429 response. The metrics show that drift checks used no more
  than half of each allowance. The half and the hour are proposed values ([Q-01](#q-01)).

<a id="pr-022"></a>
**PR-022: Put the changes of users first.**

* Requirement: A change to a resource MUST go ahead of drift checks for the API allowance.
* Source: derived from [PR-021](#pr-021): both use one allowance. Status: `accepted`.
* Acceptance: Given a drift pass in progress. When a user changes a `Pipeline`. Then the operator
  sends that change before the next drift read.

<a id="pr-023"></a>
**PR-023: Show what the operator does.**

* Requirement: The operator MUST export metrics, traces, and logs through OpenTelemetry (OTLP) only,
  with the standard `OTEL_*` settings. The metrics MUST cover the reconciles, the errors, the
  remaining API allowance, and the age of the last drift check. The operator MUST record an event
  for each write to Buildkite.
* Source: the review. Status: `accepted`.
* Acceptance: Given an OpenTelemetry Collector. When the operator reconciles a resource. Then the
  collector receives metrics, a trace, and logs with the ID of that trace, and the resource has one
  event for each write. The operator serves no `/metrics` endpoint. The user guide lists each
  metric, and a test checks the list against the code.

<a id="pr-024"></a>
**PR-024: State the evidence for each kind.**

* Requirement: Each kind MUST pass its tests against the fake API on each pull request. The parity
  table MUST say which kinds also ran against a real organization.
* Source: answer 7, and the answer to [Q-07](#q-07) (2026-12-26). Status: `accepted`.
* Acceptance: The table has `Yes`, `Partly`, or `No` for the live test of each kind. Section 12.1 of
  the target design gives the reason for each kind or field that the test organization cannot test.

<a id="pr-025"></a>
**PR-025: Publish under the MIT licence.**

* Requirement: The project MUST be MIT licensed, and each dependency MUST allow distribution with
  it. Text or code from `bk-agent-stack-orchard`, which is AGPL-3.0-or-later, MUST NOT enter without
  the agreement of each of its authors.
* Source: answer 8. Status: `accepted`.
* Acceptance: The licence check of CI passes. A pull request that copies a file from there names its
  authors.

<a id="pr-031"></a>
**PR-031: Support the current Kubernetes versions.**

* Requirement: The operator MUST run on each minor version that the Kubernetes project supports at
  the time of a release.
* Source: the review. Status: `accepted`.
* Acceptance: CI installs both charts on the oldest and the newest of these versions, and it runs
  the lifecycle of one kind.

## 6. Open questions

Each row is an assumption that no test or answer has confirmed.

| ID | Question | Used by | Closed by |
|---|---|---|---|
| <a id="q-01"></a>Q-01 | What do the batched reads cost for 2,000 pipelines, and which fields does the REST pipeline list return? | [PR-021](#pr-021), [ADR-0003](../adrs/0003-read-in-batches-within-one-rate-budget.md) | A spike on the test organization, before the read cache is built |
| <a id="q-02"></a>Q-02 | Can the operator use workload identity federation from Kubernetes? | Target design, section 8 | A spike, after Buildkite enables the preview. It needs a Pro or Enterprise plan. |
| <a id="q-03"></a>Q-03 | Does an archived pipeline keep its name and its slug? The [Buildkite documentation](https://buildkite.com/docs/apis/rest-api/pipelines) says so for the slug, and the Terraform provider for the name (checked 2026-12-25). | [PR-007](#pr-007), [PR-009](#pr-009) | A test on the test organization |
| <a id="q-04"></a>Q-04 | Does a read return an object immediately after its create? | [PR-006](#pr-006), [ADR-0004](../adrs/0004-prove-ownership-before-a-write.md) | A test on the test organization |
| <a id="q-08"></a>Q-08 | What does a create do when the requested slug is in use? Buildkite documents a suffix such as `-1` for a derived slug only. | Target design, section 4.1 | A test on the test organization |
| <a id="q-09"></a>Q-09 | Which GraphQL errors prove that a mutation changed nothing? | [PR-006](#pr-006) | A test on the test organization |
| <a id="q-05"></a>Q-05 | Is `buildkite.wright.codes` the right API group? It is hard to change after a release. The owner keeps it for now (2026-12-26). | Every kind | The owner, before the first release |
| <a id="q-10"></a>Q-10 | Can the test organization still start the 30-day trial of Buildkite, and does it include the Enterprise features? The [pricing page](https://buildkite.com/pricing) calls it an all-access trial (checked 2026-12-26). | [PR-024](#pr-024), [Q-02](#q-02) | The owner asks Buildkite, before the work on the first kind that needs a paid plan |

### 6.1 Answered questions

The owner answered these questions on 2026-12-26. An answer that needs a later step names its owner
and its trigger.

| ID | Question | Answer |
|---|---|---|
| <a id="q-06"></a>Q-06 | Which of the 34 resources does the current Terraform configuration use? | Assume all of them. [Q-11](#q-11) then took `agent_token` out. The dependencies between the kinds therefore set the order of the work, and preview kinds come last. |
| <a id="q-07"></a>Q-07 | Are teams available on the test organization? | Not yet. It is on the Free plan, and Teams is off. Buildkite documents [Teams on every plan](https://buildkite.com/docs/platform/team-management/permissions) (checked 2026-12-26), so the owner turns it on before the spike of [Q-01](#q-01). The Terraform provider still documents it as a Business and Enterprise feature. |
| <a id="q-11"></a>Q-11 | Does the operator manage unclustered agent tokens? | No. The operator supports the tokens of a cluster only, so `agent_token` is out of scope. |
