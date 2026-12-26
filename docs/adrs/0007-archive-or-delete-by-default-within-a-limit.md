---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0007: Archive or delete by default, within a limit

## Summary

A deleted resource can delete its Buildkite object, archive it, or leave it. The decision is to
archive a pipeline and to delete any other object, with an opt-out on each resource. An hourly limit
holds back a mass deletion. The cost is that a planned removal of many objects takes hours, or needs
a changed setting.

## Context

The owner answered on 2026-12-24 that a deleted resource archives a pipeline and deletes the rest,
with an opt-out ([PR-009](../product/requirements.md#pr-009), [PR-010](../product/requirements.md#pr-010)). An archived pipeline keeps its builds, and a person can
unarchive it. A deleted team, queue, or token cannot come back.

The usual sources of a mass deletion are not decisions about Buildkite. A GitOps tool prunes a path
that moved. A person deletes a namespace. A person removes a definition, and Kubernetes then deletes
each resource of that kind. Each case can reach 2,000 pipelines ([PR-026](../product/requirements.md#pr-026), [PR-029](../product/requirements.md#pr-029)).

## Goals and non-goals

Goals:

* **Matches the declaration.** An object without a resource does not stay in Buildkite unnoticed.
* **Survives a mistake.** A person can stop a mass deletion before it reaches most objects.
* **No extra step.** The deletion of one resource needs no second action.
* **Works with GitOps.** A normal prune finishes without a person.

Non-goals:

* A backup of the deleted objects.
* A limit on updates.

## Options considered

The first question is the default for one resource.

**Leave the object.** `Orphan` is the default. No mistake can delete anything. However, old teams,
tokens, and queues stay in Buildkite, and a token that nobody manages is a risk.

**Archive or delete.** The object follows its resource, as in Terraform. A mistake reaches
Buildkite.

**A required choice.** Each resource has to set the policy. Nobody is surprised. However, 2,000
pipelines get one more line, and people copy it without a decision.

| Goal | Leave | Archive or delete | Required choice |
|---|---|---|---|
| Matches the declaration | No | Yes | Partly |
| Survives a mistake | Yes | No | Partly |
| No extra step | Yes | Yes | No |
| Works with GitOps | Yes | Yes | Yes |

The second question is the protection against many deletions.

**An hourly limit.** The first deletions happen at once, and the rest wait. A person has time to
act. Up to the limit, a mistake still reaches Buildkite.

**A pause above a threshold.** Nothing more happens until a person approves. A mistake reaches fewer
objects. However, a planned prune stops at night until a person arrives, and a slow series of
deletions stays below the threshold.

**An approval for each deletion.** Nothing happens by mistake. However, each GitOps prune waits for
a person, and people learn to approve without a check.

| Goal | Hourly limit | Pause | Approval |
|---|---|---|---|
| Matches the declaration | Yes | Partly | Partly |
| Survives a mistake | Partly | Yes | Yes |
| No extra step | Yes | Yes | No |
| Works with GitOps | Yes | Partly | No |

## Decision

Archive or delete by default, with an hourly limit. The default keeps Buildkite equal to the
declaration. The limit then covers its one weakness, a mistake with many resources, and it needs no
person for a normal prune.

* `spec.deletionPolicy` is `Archive` by default for pipelines, deployables, and release resources,
  and `Delete` for other kinds. `Orphan` MUST be available on every kind.
* The settings kinds have no object to delete, so their settings stay.
* The operator MUST count deletions and archives over the whole install and across restarts. The
  default limit is 50 in an hour. `0` stops them all.
* If Kubernetes is deleting the definition of a kind, the operator MUST leave the objects of that
  kind.
* The platform team can set all deletions to `Orphan` with one install setting.

## Consequences

Good:

* A bad prune of 2,000 pipelines archives at most 50 in the first hour, and a person can unarchive
  them.
* The removal of the definitions, or an uninstall, does not reach Buildkite.

Bad:

* A mistake with fewer than 50 resources happens in full. For a kind other than a pipeline, the
  objects are lost.
* A planned removal of 500 pipelines takes 10 hours, unless the platform team raises the limit.
* A namespace with waiting resources stays in the state `Terminating`.
* The platform team needs an alert on held deletions, or nobody uses the time that the limit gives.

Review this decision after the first real mass deletion, or if teams raise the limit as a habit.

## Confirmation

* A test deletes 2,000 resources, restarts the operator, and counts the writes of the first hour.
* A test deletes a definition while the operator runs, and finds no write.
* A test of each kind covers its default and `Orphan`.
