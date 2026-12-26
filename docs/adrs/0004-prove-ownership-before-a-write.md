---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0004: Prove ownership before a write

## Summary

The operator can damage an organization in two ways: it creates an object twice, or it takes over an
object of another team. The decision is one rule for both. The operator writes only to an object
that it can prove it owns. When it cannot prove this, it stops and reports. The cost is that a
person has to act in cases that the operator could guess.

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

## Goals and non-goals

Goals:

* **No second object.** An unknown result never leads to a copy ([PR-006](../product/requirements.md#pr-006)).
* **No copies after lost access.** A "not found" answer for many objects does not lead to a create
  ([PR-011](../product/requirements.md#pr-011)).
* **No takeover between teams.** A name or an ID alone does not give control of an object ([PR-007](../product/requirements.md#pr-007),
  [PR-008](../product/requirements.md#pr-008)).
* **Works for every kind.** Kinds without a unique name have the same protection.
* **No action by a person.** The operator repairs itself where it can.

Non-goals:

* What a deleted resource does to its object.
* A lock between two installs.

## Options considered

**Create again when in doubt.** This is the default of many controllers. It also creates a missing
object again. It repairs itself, and it can leave a second agent token that nobody knows about.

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
| No copies after lost access | No | Partly | Partly | Yes |
| No takeover between teams | Yes | No | Yes | Yes |
| Works for every kind | Yes | No | No | Yes |
| No action by a person | Yes | Yes | Yes | Partly |

## Decision

Record the intent, then prove ownership. It is the only option that prevents both kinds of damage
for every kind. An action by a person in a few cases costs less than a second token that nobody
knows, or a lost pipeline.

**Create.** The operator MUST save a pending record in the status before it sends a create. When the
result is unknown, it searches by the key of the kind. It continues only with one match that is
newer than the record. In any other doubtful case, it stops with the reason `CreateUncertain`. A
GraphQL error can arrive with HTTP 200, so the operator treats an error that it does not know as an
unknown result.

**Adopt.** A resource adopts an object only through `spec.externalID`. The install settings MUST
allow that namespace to adopt that external ID. Permission for a whole namespace is not enough,
because a user could take over the pipeline of another team during a migration. An observe-only
resource needs a separate permission, which does not allow adoption. A change from observe-only to
full management MUST have the adoption permission. A create that meets an existing object MUST stop
with the reason `AlreadyExists`. If two resources claim one object, the first keeps it, also when
both start at the same time.

**Missing.** The operator MUST NOT recreate an object that disappeared. It stops with the reason
`ExternalObjectMissing`.

**Act.** The operator MUST change or delete only an object that the resource created or adopted, as
its status records. An observed object also has its external ID in the status, but the resource does
not own it. The rule also covers a resource that a user deletes directly after a change to full
management.

The external ID and the pending record are in the status, not in an annotation. A user who can edit
a resource can edit its annotations, and could point it at another object. The roles in the Helm
chart MUST NOT give users write access to the status.

## Consequences

Good:

* No failure of the operator or of its credential can copy many objects.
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
* The platform team lists each external ID that a namespace adopts. `bk-migrate` writes this list.

## Confirmation

* Tests stop the operator before and after each step of a create, for each kind.
* A test gives a 404 for every object, and checks that no create follows.
* A test changes each user-editable field, and checks that no other object receives a write.
