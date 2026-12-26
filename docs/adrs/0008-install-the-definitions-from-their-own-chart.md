---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0008: Install the definitions from their own chart, and keep them

## Summary

The custom resource definitions need an install and an upgrade, and their removal can delete objects
in Buildkite. The decision is a separate chart that renders them as templates, with a policy that
makes Helm keep them. A value of the chart turns on a preview kind. The cost is a second chart to
install, and definitions that a person has to delete.

## Context

When Kubernetes deletes a definition, it deletes each resource of that kind. The finalizer of each
resource then archives or deletes its object in Buildkite. One `helm uninstall` could reach 2,000
pipelines ([PR-029](../product/requirements.md#pr-029)).

Helm handles a definition in one of two ways (checked 2026-12-25). It installs a file in the
[`crds/` directory](https://helm.sh/docs/chart_best_practices/custom_resource_definitions/) once, and it never upgrades or deletes it. It handles a definition in a template
like any other object, so an uninstall deletes it. The annotation `helm.sh/resource-policy: keep`
stops that deletion.

A default install has no preview kind ([PR-002](../product/requirements.md#pr-002)), so the definitions need a switch.

## Goals and non-goals

Goals:

* **Safe removal.** An uninstall, or a removed setting, keeps the definitions and their resources
  ([PR-029](../product/requirements.md#pr-029)).
* **Upgrades.** A new release updates the definitions with the normal tools.
* **Preview switch.** The API server knows a preview kind only after the platform team turns it on
  ([PR-002](../product/requirements.md#pr-002)).
* **Few rights.** The operator cannot change definitions ([PR-028](../product/requirements.md#pr-028)).
* **One step.** A user installs one thing. This goal is the least important one.

Non-goals:

* The conversion between versions of a kind.
* A deletion of a definition by a person. [ADR-0007](0007-archive-or-delete-by-default-within-a-limit.md) covers what the operator does then.

## Options considered

**The `crds/` directory of the operator chart.** One install does everything, and an uninstall keeps
the definitions. However, an upgrade leaves the old ones, and the files are not templates, so no
value can select a preview kind.

**One chart with a switch.** The definitions are templates of the operator chart, with `keep` and a
value such as `crds.install`. One release does everything. However, the definitions and the operator
change in one step, and a user who manages the definitions apart needs the switch and another source
for them.

**A separate chart.** `bk-operator-crds` has the definitions as templates with `keep`, and
`bk-operator` has the rest. The team upgrades the definitions first. Only the person who installs
the first chart needs rights on definitions.

**An operator that installs its own definitions.** The versions always match. However, the operator
needs the right to change definitions in the whole Kubernetes cluster, and a GitOps tool does not
see them.

| Goal | `crds/` directory | One chart | Separate chart | Operator installs |
|---|---|---|---|---|
| Safe removal | Yes | Yes | Yes | Yes |
| Upgrades | No | Yes | Yes | Yes |
| Preview switch | No | Yes | Yes | Yes |
| Few rights | Yes | Yes | Yes | No |
| One step | Yes | Yes | No | Yes |

## Decision

Install the definitions from a separate chart, as templates that Helm keeps. The single chart meets
the same goals and needs one step less. The separate chart wins because the definitions have another
owner and another life: a person with rights on the whole Kubernetes cluster installs them, they
come first in each upgrade, and they stay after the operator goes.

* Each definition MUST have the annotation `helm.sh/resource-policy: keep`. The script that
  generates the chart adds it, and fails if it cannot.
* The chart has the value `previews`, a list of kinds with the default `[]`. The definition of a
  preview kind MUST be inside a condition on this list. The definitions of the other kinds have no
  condition.
* The operator chart has its own `previews` list, which starts the controllers.
* To turn a preview on, the team adds the kind to the first chart, and then to the second.
* To turn it off, the team removes the kind from both. `keep` then leaves the definition and its
  resources. The API server still accepts the kind, but no controller acts on it, and Helm does not
  update the definition.
* A person who wants to remove the definition deletes it with `kubectl`, after the steps in section
  2.1 of the [target design](../architecture/target-design.md).

## Consequences

Good:

* No Helm command deletes a definition, so none starts a mass deletion.
* The operator needs only the right to read its definitions.

Bad:

* The user installs and upgrades two charts, in the right order.
* The two `previews` lists can differ. The operator reports a kind that is on without a definition.
* After a preview is turned off, `kubectl` still accepts its resources, and nothing answers. The
  notes of the chart say so.
* A kept definition still names its old Helm release. A new release with another name or namespace
  has to take the ownership.

Review this decision if users install the charts in the wrong order often.

## Confirmation

* A test renders the chart with the default values and finds no preview kind. It renders each
  preview kind by name.
* A test finds the annotation on every definition.
* A test in a real Kubernetes cluster turns a preview on and off, uninstalls both charts, and finds
  the definition and its resource.
