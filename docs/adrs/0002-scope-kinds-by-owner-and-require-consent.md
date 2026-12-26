---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0002: Scope kinds by owner, and require consent for shared objects

## Summary

A platform team and app teams share one install, and one Buildkite credential serves all of them.
Buildkite therefore cannot tell the teams apart, and the operator has to. The decision has two
parts. The platform team owns cluster-scoped kinds, and app teams own namespaced kinds. A shared
object names the namespaces that can use it.

## Context

The credential of the operator needs wide access. It creates teams, clusters, and organization
rules. Each write looks the same to Buildkite, so its permissions do not limit an app team.

A pipeline in a Buildkite cluster can use the queues of that cluster, and it can reach its secrets.
A reference from a pipeline to a cluster is therefore a grant of access, not only a link.

The owner decided on 2026-12-24 that both teams use the operator ([PR-014](../product/requirements.md#pr-014)).

## Goals and non-goals

Goals:

* **Normal namespace roles.** An app team needs no cluster-wide right ([PR-014](../product/requirements.md#pr-014)).
* **One declaration.** Two namespaces cannot declare the same organization object.
* **No access to other teams.** A reference gives no access that the platform team did not allow
  ([PR-015](../product/requirements.md#pr-015)).
* **Few kinds.** The platform team learns and grants as few kinds as possible.

Non-goals:

* The number of organizations in an install, which [PR-013](../product/requirements.md#pr-013) sets.
* Permission to adopt an existing object.

## Options considered

**Every kind namespaced.** Kubernetes roles are simple. However, a team or an organization setting
has no natural namespace, and two namespaces can declare the same one.

**Every kind cluster-scoped.** Names are unique. However, app teams then need cluster-wide rights to
write a pipeline.

**Scope by owner, with references that need no consent.** An app team can attach a pipeline to any
cluster by its name, and so use the queues and the secrets of another team.

**Scope by owner, with consent on the shared object.** The Kubernetes Gateway API uses this pattern
for routes that attach to a gateway. The platform team lists the namespaces on each shared object.

**Scope by owner, with a separate grant kind.** One more kind holds the grants, like
`ReferenceGrant` in the Gateway API. It fits when the owner of the object cannot edit it. Here the
platform team owns the shared objects, so a field is enough.

| Goal | All namespaced | All cluster-scoped | No consent | Consent field | Grant kind |
|---|---|---|---|---|---|
| Normal namespace roles | Yes | No | Yes | Yes | Yes |
| One declaration | No | Yes | Yes | Yes | Yes |
| No access to other teams | No | No | No | Yes | Yes |
| Few kinds | Yes | Yes | Yes | Yes | No |

## Decision

Scope each kind by its owner, and put consent in a field of the shared object. Only the two options
with consent meet the goal "No access to other teams". The field needs one kind less than the grant,
and the platform team owns every shared object, so the grant kind gives nothing more.

* Kinds that apply to the whole organization, and `Cluster`, are cluster-scoped. The other kinds are
  namespaced. The [target design](../architecture/target-design.md) lists each kind.
* A cluster-scoped kind that others refer to has `spec.allowedNamespaces`. The default allows none.
* A reference between namespaced resources stays in one namespace. A cluster-scoped resource can
  refer to any namespace, because the platform team owns it.
* A new pipeline MUST name its cluster. Buildkite puts a pipeline without one in the default cluster
  of the organization, which would skip the consent.
* A KMS key for signing is a shared object. The install settings list each key with its namespaces,
  and a resource names an entry.
* Fields that take a raw Buildkite ID are refused, except in namespaces that the install settings
  list.

## Consequences

Good:

* An app team works with ordinary namespace roles.
* The platform team can see on a `Cluster` which namespaces can use it.

Bad:

* The operator cannot create a pipeline outside a cluster. It can adopt one.
* Consent by namespace label is only as strong as the control of namespace labels. The label
  `kubernetes.io/metadata.name` is safe, because Kubernetes sets it.
* The operator cannot stop a change that an app team makes directly in Buildkite.
* Consent that ends does not detach a pipeline. The operator reports the resource, and it stops the
  writes for it.

## Confirmation

* Tests for each kind with a reference show that nothing is sent to Buildkite without consent.
* A test with only the app team role shows that it cannot write a cluster-scoped kind.
