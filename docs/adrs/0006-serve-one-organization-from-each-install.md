---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0006: Serve one organization from each install

## Summary

An install could manage one Buildkite organization or several. The decision is one organization,
which the install settings name with its credential. No resource selects an organization. The cost
is a second Kubernetes cluster for a second organization.

## Context

The owner has one organization with about 2,000 pipelines, and answered on 2026-12-24 that an
install manages one ([PR-013](../product/requirements.md#pr-013)). The choice is hard to change later, because it decides the fields of
every kind.

In [ADR-0002](0002-scope-kinds-by-owner-and-require-consent.md), the platform team owns cluster-scoped kinds, such as `Cluster` and `Team`. The names
of these kinds are unique in a Kubernetes cluster. The rate limits of Buildkite apply to each user
and each organization, so each organization needs its own budget.

## Goals and non-goals

Goals:

* **Simple resources.** An app team does not select an organization or a credential.
* **Small damage.** A mistake or a stolen credential reaches one organization.
* **A second organization is possible.** A user with two organizations has a way to manage both.
* **Room to change.** A later version can add organizations without a break for users.

Non-goals:

* The move of a pipeline between organizations.

## Options considered

**One organization for each install.** The install settings hold the slug and the credential.
Resources have no field for them. A second install needs another Kubernetes cluster, because both
would share the definitions and the names of the cluster-scoped kinds.

**A configuration kind, selected by each resource.** Crossplane uses this pattern: a
`ProviderConfig` holds a credential, and each resource refers to one. One operator then serves many
organizations. Each resource gets one more reference, and each configuration needs consent for its
namespaces. A wrong reference creates an object in the wrong organization.

**One organization for each namespace.** The namespace selects the configuration, for example with
an annotation. Resources stay simple. However, cluster-scoped kinds have no namespace, so they need
another rule.

**Several installs in one Kubernetes cluster.** Each install handles the resources with its class,
like an ingress class. The definitions are shared, so all installs need compatible versions. A
resource without a class belongs to nobody.

| Goal | One for each install | Configuration kind | One for each namespace | Class for each install |
|---|---|---|---|---|
| Simple resources | Yes | No | Partly | No |
| Small damage | Yes | No | No | Yes |
| A second organization is possible | Partly | Yes | Yes | Yes |
| Room to change | Yes | — | No | — |

"—" shows that the option already has several organizations.

## Decision

Serve one organization from each install. It is the only option with simple resources and small
damage, and the owner has one organization. The missing part, a second organization in one
Kubernetes cluster, has no user today.

* The install settings MUST name the organization and its credential.
* A resource MUST NOT have a field that selects either.
* The operator MUST record the ID of the organization in a ConfigMap, and MUST stop at the start if
  the slug in its settings leads to another ID. Otherwise each resource would look for its object in
  the wrong organization. The record holds the ID and not the slug, because an organization can get
  a new slug. Buildkite describes the ID as immutable ([Buildkite documentation](https://buildkite.com/docs/pipelines/security/oidc/aws), checked
  2026-12-26).

## Consequences

Good:

* No resource can reach another organization by mistake.
* One budget and one snapshot serve the whole process.

Bad:

* A second organization needs a second Kubernetes cluster.
* A test organization needs its own Kubernetes cluster too.

A later version can add an optional reference to a configuration kind. A resource without it keeps
the organization of the install, so this change does not break a user. Review this decision when a
user needs two organizations in one Kubernetes cluster.

## Confirmation

* A test of the API types finds no field for an organization or a credential of the operator.
* A test starts the operator with the slug of another organization, and it stops without a write to
  Buildkite.
* A test gives the same organization a new slug, and the operator starts.
