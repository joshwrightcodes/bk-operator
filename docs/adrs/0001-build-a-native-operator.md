---
status: proposed
date: 2026-12-24
decision-makers: Josh Wright
---

# ADR-0001: Build a native operator with controller-runtime

## Summary

The project needs a Kubernetes operator that covers the 34 resources of the Buildkite Terraform
provider. The decision is to write it in Go with controller-runtime: one shared reconciler, and one
small adapter for each kind. The cost is an adapter written by hand for each kind, where a generator
could give all of them at once.

## Context

No operator with custom resources for Buildkite objects turned up in a search on 2026-12-24.
[`buildkite/buildkite-operator`](https://github.com/buildkite/buildkite-operator) is a Helm chart for
runner pools, and it defines no custom resources.

The Terraform provider is the reference for coverage ([PR-001](../product/requirements.md#pr-001)). It is written in Go, and its
licence is MIT. Its resources use three kinds of call: GraphQL, REST, and a mix of both for one
object. A pipeline is such a mix. The provider writes its main fields through GraphQL, and its slug
and repository settings through REST.

Three requirements go beyond a call for each object. Two teams share an install
([PR-014](../product/requirements.md#pr-014)), an interrupted create must not repeat ([PR-006](../product/requirements.md#pr-006)), and 2,000 pipelines
have to fit in the API limits ([PR-021](../product/requirements.md#pr-021)).

## Options considered

**A native operator.** The project owns the reconciler and the API types. Users install one operator
and its custom resources. The project writes and tests an adapter for each kind.

**A Crossplane provider, generated from the Terraform provider.** Upjet generates the kinds from the
Terraform schema, so coverage comes early. Every user then has to run Crossplane. The generated
kinds follow the Terraform schema, with its raw Buildkite IDs, and the Terraform provider reads each
object on its own. Batched reads would need a change in that provider.

**A wrapper that runs Terraform.** An operator runs Terraform for each resource or each group. It
needs little code. However, it keeps a state file, a lock, and a slow plan for each group, and these
are what the owner wants to leave.

| Goal | Native | Crossplane | Terraform wrapper |
|---|---|---|---|
| Early coverage of 34 resources | No | Yes | Yes |
| Nothing else to install | Yes | No | Partly |
| Batched reads for 2,000 pipelines | Yes | No | No |
| Consent between teams | Yes | Partly | No |
| Control of interrupted creates | Yes | Partly | No |

## Decision

Build a native operator with controller-runtime. The owner chose this on 2026-12-24.

One shared reconciler MUST own finalizers, conditions, references, adoption, deletion, and the rate
budget. An adapter MUST only map fields and call the API. The first kind, `Cluster`, proves the
interface before other kinds start.

## Consequences

Good:

* The safety rules are in one place, so each kind gets them, and one test suite covers them.
* The API can use Kubernetes references instead of raw IDs.
* The project can reuse the GraphQL queries of the Terraform provider under its MIT licence, with
  its notice.

Bad:

* Coverage arrives one kind at a time.
* The Terraform provider adds resources often, and the project has to follow. A weekly check
  compares its resource list with the parity table.
* A mistake in the shared reconciler affects every kind.

Review this decision if Buildkite publishes its own operator for these objects.

## Confirmation

* A test runs the same lifecycle cases for each registered kind.
* A lint rule stops an adapter from importing the Kubernetes client.
