---
status: accepted
date: 2026-12-26
decision-makers: Josh Wright
---

# ADR-0003: Read in batches, within one rate budget

## Summary

A read for each object cannot check 2,000 pipelines within the Buildkite API limits. The decision is
to read objects in batches into a shared snapshot, and to send every call through one rate budget.
REST lists serve the objects of the organization. GraphQL serves the children of many parents in one
query. The cost is a snapshot that can be out of date, so the operator reads an object again before
it corrects drift.

## Context

These are the [default limits](https://buildkite.com/docs/platform/limits) for one user, checked on
2026-12-24:

| API | Limit for each user | Limit for the organization |
|---|---|---|
| REST | 50 requests a minute | 200 requests a minute |
| GraphQL | 5,000 points in 5 minutes | 20,000 points in 5 minutes |

A [REST list](https://buildkite.com/docs/apis/rest-api) returns up to 100 objects in a page. GraphQL
charges [one point for each object](https://buildkite.com/docs/apis/graphql/graphql-resource-limits)
that a query returns, and nothing for a plain field. One query can request up to 50,000 points.

These figures compare a pass over 2,000 pipelines. They are calculations, not measurements
([Q-01](../product/requirements.md#q-01)).

| Method | Cost of a pass | Share of the hourly allowance of a user |
|---|---|---|
| One REST read for each pipeline | 2,000 requests, 40 minutes | 67% |
| REST list, 100 in a page | 20 requests | Less than 1% |
| GraphQL, with the fields and two teams of each pipeline | About 24,000 points, five windows | 40% |
| GraphQL, plain fields only | About 2,000 points | 3% |
| REST list of schedules, one request for each pipeline | 2,000 requests | 67% |
| **The chosen mix:** REST list, and GraphQL for plain fields, two teams, and one schedule | 20 requests and about 20,000 points | Less than 1%, and 33% |

The chosen mix costs `5 + 2t + s` points for a pipeline with `t` teams and `s` schedules: one for
the pipeline, two for each of the two connections, two for each team, and one for each schedule.
This follows the example of Buildkite, which counts `edges` once for a connection. If Buildkite
counts each edge, the cost is `4 + 3t + 2s`, and the pass costs 24,000 points, or 40%.

Half of the allowance is 30,000 points an hour, or 15 for each pipeline. An hourly pass with two
teams therefore stops fitting above 6 schedules for each pipeline, or above 2 if each edge counts.
Other kinds, such as test suites and registries, use the same allowance. If a pass does not fit, it
takes longer than the interval, and the drift checks do not use more than their share. Two changes
can lower the cost: a longer interval for child objects, and a REST list of the pipelines of each
team. The spike of [Q-01](../product/requirements.md#q-01) measures the formula first.

The 24,000 points of the full GraphQL read come from about 12 objects for a pipeline: the pipeline,
its cluster, repository, provider, settings, steps, and team list, and the entries of two teams.

The REST list is cheap, but its documented example leaves out some fields. The YAML steps, the tags,
and the cluster are among them. The client library of Buildkite has these three fields, but it does
not have `allow_rebuilds`, `color`, or `emoji`. GraphQL returns those as plain fields.

## Goals and non-goals

Goals:

* **Half of the allowance.** Drift checks of 2,000 pipelines, with their teams and schedules, use at
  most half of each allowance ([PR-021](../product/requirements.md#pr-021)).
* **Every kind.** The read path covers each of the 34 resources ([PR-001](../product/requirements.md#pr-001)).
* **No Enterprise plan.** The read path works on the test organization ([PR-024](../product/requirements.md#pr-024)).
* **One client style.** A contributor learns one way to call Buildkite. This goal is the least
  important one.

Non-goals:

* The order of the changes that users make.
* A cache that outlives a restart.

## Options considered

**Read each object on its own.** The code is simple, and each read is current. One pass uses most of
the allowance, and the schedules and the teams do not fit at all.

**GraphQL for every read.** One API serves every read. A full pipeline pass uses 40% of the hourly
allowance before any schedule, and some objects exist only in REST.

**REST for every read.** Lists are cheap for objects of the organization. Children need one list for
each parent, which costs as much as single reads.

**The cheapest batch for each kind.** The adapter of each kind selects a REST list, a GraphQL query,
or both. Two client styles are necessary.

**Webhooks or the audit log instead of reads.** Changes would arrive at once. However, the audit log
is an Enterprise feature, and an endpoint for webhooks is one more thing to expose. A periodic read
stays necessary for missed events.

| Goal | Each object | GraphQL only | REST only | Cheapest batch | Events |
|---|---|---|---|---|---|
| Half of the allowance | No | Partly | Partly | Yes | Yes |
| Every kind | Yes | No | No | Yes | No |
| No Enterprise plan | Yes | Yes | Yes | Yes | No |
| One client style | No | Yes | Yes | No | No |

## Decision

Use the cheapest batch for each kind, and one rate budget for the install. It is the only option
that covers every kind within half of the allowance and needs no Enterprise plan. A second client
style is an acceptable cost, because the adapter hides it.

* The operator MUST read pipelines, clusters, teams, and other organization objects through REST
  lists where the list returns the fields. It uses a GraphQL query of plain fields for the rest.
* The operator uses GraphQL for children of many parents, such as schedules and team access.
* Each call to Buildkite MUST go through one budget. The budget reads the `RateLimit-*` and
  `RateLimit-User-*` headers, because an organization can have other limits.
* Changes of users go first. Drift checks MUST use no more than half of the allowance by default.
* A setting that needs one request for each object, such as `github_webhooks_enabled`, has its own
  interval. The default is one day, and only resources that set it are read.
* The operator MUST read an object on its own before it corrects drift, and before it reports the
  object as missing.
* The default interval is one hour. The spike of [Q-01](../product/requirements.md#q-01) confirms or changes it.

`go-buildkite` serves REST, and `genqlient` serves GraphQL. A small REST call of the project covers
an endpoint that `go-buildkite` lacks, such as portals.

## Consequences

Good:

* Drift checks leave most of the allowance for changes and for other tools.
* Buildkite can raise a limit, and the operator uses it without a release.

Bad:

* Drift stays for up to an hour, plus the time of a pass.
* The operator holds a snapshot of 2,000 pipelines in memory.
* An adapter can need two reads to see one object.
* The organization limit is shared with every other tool. The budget sees it only through the
  headers.

Review this decision if the spike shows that a pass costs more than half of the allowance.

## Confirmation

* A load test with 2,000 pipelines and the default limits completes a pass each hour without a 429
  response ([PR-021](../product/requirements.md#pr-021)).
* A test shows that a stale snapshot does not undo a newer change.
