---
status: proposed
date: 2026-12-24
decision-makers: Josh Wright
---

# ADR-0004: Prove ownership before a write

## Summary

The operator can damage an organization in three ways: it creates an object twice, it takes over an
object of another team, or it deletes too much. The decision is one rule for all three. The operator
writes only to an object that it can prove it owns. When it cannot prove this, it stops and reports.
The cost is that a person has to act in cases that the operator could guess.

## Context

Buildkite gives an object its ID when it creates the object. The operator can stop between that
moment and the save of the ID. A timeout has the same effect: the result of the create is unknown.
The Buildkite API documents no idempotency key (checked 2026-12-24).

Some kinds have a key to look for. A pipeline has a unique name and slug, and a cluster queue has a
unique key. Other kinds, such as an agent token and a schedule, have only a description or a label,
which can repeat.

Adoption is a takeover. After it, a deleted resource archives the pipeline. If any namespace could
adopt, an app team could archive the pipeline of another team.

A "not found" answer is not a proof of deletion. With a workload identity, Buildkite documents a 404
for an object that the token cannot access.

The owner decided on 2026-12-24 that a deleted resource archives a pipeline and deletes any other
object, with an opt-out on each resource.

## Options considered

**Create again when in doubt.** This is the default of many controllers. It repairs itself, and it
can leave a second agent token that nobody knows about.

**Adopt any object with a matching name.** An interrupted create repairs itself. However, a name
becomes enough to take over the object of another team.

**Mark each object in Buildkite.** An owner mark, such as a tag, gives a proof that both sides see.
Only pipelines have tags. The mark would also show as a difference in Terraform during the
migration.

**Record the intent, then prove.** The operator saves in the status that a create starts. After a
restart, it searches for an object that matches the key and is newer than the record. It continues
only when one object matches.

| Goal | Create again | Adopt by name | Mark | Record and prove |
|---|---|---|---|---|
| No second object | No | Partly | Partly | Yes |
| No takeover between teams | Yes | No | Yes | Yes |
| Works for every kind | Yes | No | No | Yes |
| No action by a person | Yes | Yes | Yes | Partly |

## Decision

Record the intent, then prove ownership.

**Create.** The operator MUST save a pending record in the status before it sends a create. When the
result is unknown, it searches by the key of the kind. It continues only with one match that is
newer than the record. In any other doubtful case, it stops with the reason `CreateUncertain`. A
GraphQL error can arrive with HTTP 200, so the operator treats an error that it does not know as an
unknown result.

**Adopt.** A resource adopts an object only through `spec.externalID`, and only in a namespace that
the install settings allow. An observe-only resource needs the same permission, whether it names an
ID or a key. A create that meets an existing object MUST stop with the reason `AlreadyExists`. If
two resources claim one object, the first keeps it.

**Missing.** The operator MUST NOT recreate an object that disappeared. It stops with the reason
`ExternalObjectMissing`.

**Delete.** `spec.deletionPolicy` is `Archive` by default for pipelines, deployables, and release
resources, and `Delete` for other kinds. `Orphan` is available on every kind. The operator MUST act
only on the external ID in the status. An hourly limit for the whole install holds back a mass
deletion, and the platform team can set it to zero.

The external ID and the pending record are in the status, not in an annotation. A user who can edit
a resource can edit its annotations, and could point it at another object. The roles in the Helm
chart MUST NOT give users write access to the status.

## Consequences

Good:

* No failure of the operator can copy or remove many objects at once.
* An app team can move an object into its control only where the platform team agreed.

Bad:

* A person has to resolve each `CreateUncertain` and `ExternalObjectMissing`. Terraform would create
  the missing object at the next apply.
* A restore of resources without their status loses the IDs. The resources then stop with
  `AlreadyExists`, and a recovery command connects them again. For this, the operator refuses a
  second object with the same description or label, which Buildkite would allow.
* A deleted `Pipeline` that comes back meets its archived pipeline, and it needs adoption
  ([Q-03](../product/requirements.md#q-03)).
* Two installs that manage one organization do not see each other.
* A planned deletion of many objects takes hours, unless the platform team raises the limit.

## Confirmation

* Tests stop the operator before and after each step of a create, for each kind.
* A test gives a 404 for every object, and checks that no create follows.
* A test changes each user-editable field, and checks that no other object receives a write.
