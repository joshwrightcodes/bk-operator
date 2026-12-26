---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0005: Migrate from Terraform state, in observe-only mode

## Summary

About 2,000 pipelines have to move from Terraform to the operator, and none can be created again.
The decision is a `bk-migrate` command that converts Terraform state into observe-only manifests. A
batch moves only when the operator reports no difference for it. The cost is a period in which both
tools know the same objects, and a command that has to read secrets.

## Context

Terraform state holds the Buildkite ID of each object and the links between them. It also holds
one-time values, such as agent tokens, which Buildkite does not return again. The state holds them
in plain text.

These facts about the provider were checked on 2026-12-24, at commit `9f15efd`:

* `buildkite_cluster_agent_token` has no import. After Terraform
  forgets a token, only the earlier state can bring it back.
* `value_wo` of a cluster secret, and the write-only values of a notification service, are never in
  the state.
* `buildkite_signed_pipeline_steps` has no object in Buildkite. It keeps both the unsigned and the
  signed steps in the state.

Terraform 1.7 and later can forget a resource with a `removed` block and `destroy = false`. The
block takes a whole resource, not one key of a `for_each`. For one key, `terraform state rm` is
necessary.

## Goals and non-goals

Goals:

* **Keeps each object.** No object is created, deleted, or archived ([PR-020](../product/requirements.md#pr-020)).
* **Keeps the links.** A manifest refers to its cluster and its teams by reference, not by a raw ID
  ([PR-019](../product/requirements.md#pr-019)).
* **Keeps the token values.** Agents continue with the tokens that they have ([PR-017](../product/requirements.md#pr-017)).
* **Finds unmanaged objects.** The result shows the objects that Terraform does not know. This goal
  is the least important one.

Non-goals:

* Objects that only the Buildkite interface manages.
* Unclustered agent tokens. `bk-migrate` lists each `buildkite_agent_token` as not supported, and
  leaves it in Terraform.
* A migration from another tool.

## Options considered

**Convert the state.** The state has the IDs, the links, and the one-time values. The command needs
no access to Buildkite. It has to protect the secrets that it reads.

**Export the live organization.** The command reads Buildkite and writes manifests. It finds objects
that Terraform does not manage. It cannot recover a token value, and it has to guess the links.

**Convert the Terraform configuration.** The result stays close to what people wrote. However, the
command would have to evaluate modules, variables, and `for_each`, which Terraform already did.

**Delete and create again.** No tool is necessary. Pipelines lose their builds, and every webhook
and token changes.

| Goal | State | Live export | Configuration | Create again |
|---|---|---|---|---|
| Keeps each object | Yes | Yes | Yes | No |
| Keeps the links | Yes | Partly | Yes | No |
| Keeps the token values | Yes | No | No | No |
| Finds unmanaged objects | No | Yes | No | No |

## Decision

Convert the Terraform state, and move in batches through observe-only mode. The state is the only
source that keeps the token values, and it also keeps the objects and the links. Objects that
Terraform does not know are outside the migration.

1. **Convert.** `bk-migrate` reads the output of `terraform show -json`. It writes a manifest for
   each object, with `managementPolicy: ObserveOnly` and the external ID. A mapping file gives the
   namespace of each pipeline.
2. **Observe.** The platform team applies the manifests. Terraform is still the only writer.
3. **Compare.** A batch continues only when each resource reports no difference.
4. **Release.** The team saves a copy of the state. Then Terraform forgets the batch without a
   destroy.
5. **Take over.** The platform team allows the namespace to adopt the external IDs of the batch,
   from a list that `bk-migrate` writes. The team changes the batch to `managementPolicy: Full`. A
   pipeline changes together with its schedules and team access, or before them. The takeover keeps
   the archive state.

To go back, the team returns the batch to `ObserveOnly`, and it imports the objects into Terraform.
For `buildkite_cluster_agent_token`, it restores the entry from the saved state instead.

`bk-migrate` MUST write each secret value directly to a Kubernetes Secret. It MUST NOT write one to
a file, the terminal, or a log. It MUST list the values that the state does not hold.

## Consequences

Good:

* Each step before the release can be repeated, and none writes to Buildkite.
* The comparison tests every field mapping against real objects before the operator can write.

Bad:

* Between the release and the takeover, nothing corrects drift.
* If a Terraform run still has the batch in its configuration after the release, it can create the
  objects again. The guide has to remove the configuration first, and check for an empty plan.
* Objects that Terraform does not manage need a manifest by hand.
* A signed pipeline gets a new signature at the takeover.

## Confirmation

* A test converts a state with each of the 33 resources, and compares it with the fake API
  ([PR-019](../product/requirements.md#pr-019)).
* The guide is run in both directions on the test organization ([PR-020](../product/requirements.md#pr-020)).
* A test searches the output of the command for a known secret marker.
