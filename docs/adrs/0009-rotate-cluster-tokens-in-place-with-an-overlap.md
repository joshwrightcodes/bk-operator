---
status: proposed
date: 2026-12-25
decision-makers: Josh Wright
---

# ADR-0009: Rotate cluster tokens in place, with an overlap

## Summary

Buildkite sets the expiry of an agent token once, so a token with an expiry needs a successor. The
decision is an optional policy on `ClusterAgentToken`. The operator creates the next token, updates
the same Secret, and revokes the old token after a grace period. The cost is a resource that owns
two objects for a time.

## Context

The owner decided on 2026-12-25 that rotation is in scope ([PR-032](../product/requirements.md#pr-032)). `bk-agent-stack-orchard` is a
likely user, and it requires tokens with an expiry of 90 days or less.

The [Buildkite documentation](https://buildkite.com/docs/agent/self-hosted/tokens) gives these facts (checked 2026-12-25):

* The expiry of a token cannot change after the create.
* Buildkite returns the value only in the response to the create.
* After an expiry or a normal revocation, connected agents continue, and new agents cannot connect.

The GraphQL schema has an expiry for the tokens of a cluster, and none for an unclustered token
(provider source at `9f15efd`).

## Goals and non-goals

Goals:

* **No gap.** An agent can connect at each moment of a rotation.
* **Consumers stay the same.** A consumer keeps the name and the key of its Secret.
* **No action by a person.** A normal rotation needs nobody.
* **One object for each resource.** The rule of [ADR-0004](0004-prove-ownership-before-a-write.md) stays simple.

Non-goals:

* A response to a stolen token. A person revokes it in Buildkite, with the access of its agents.
* Unclustered tokens. Without an expiry, a missed revocation would leave a valid token for ever.
* Rotation of other secrets, such as the token of a portal.

## Options considered

**A second resource, by a person.** The operator does nothing new. The new token needs another
description and another Secret, so each consumer changes too.

**Replace at once.** The operator creates the new token, updates the Secret, and revokes the old
token immediately. An agent that starts with the old value in this moment cannot connect.

**Rotate in place, with an overlap.** Both tokens are valid for a grace period, and the Secret holds
the new one. The status has to hold the IDs of both.

**A new Secret for each token.** Each rotation writes another Secret, and the status names the
current one. The old value stays readable. However, a Deployment cannot follow a name in a status.

| Goal | By a person | At once | In place, overlap | New Secret |
|---|---|---|---|---|
| No gap | Yes | No | Yes | Yes |
| Consumers stay the same | No | Yes | Yes | No |
| No action by a person | No | Yes | Yes | Partly |
| One object for each resource | Yes | Yes | Partly | Partly |

## Decision

Rotate in place, with an overlap. It is the only option without a gap that also leaves the consumers
alone. The second object is acceptable, because its ID is in the status and it has a time for its
end.

* The policy is off by default. It has the life of a token, the time of the renewal, and the grace
  period.
* The grace period MUST be shorter than the renewal time, so the overlap never depends on an expired
  token.
* The operator MUST write the Secret before it changes the status, and MUST revoke the old token
  last.
* An unknown result of the create follows [ADR-0004](0004-prove-ownership-before-a-write.md). The current
  token MUST stay valid in that case.
* A revocation MUST NOT remove the access of connected agents.

## Consequences

Good:

* A short expiry costs no work, so teams can use one.
* A failed rotation has the whole renewal time for a repair.

Bad:

* The external ID of the resource changes at each rotation. A tool that stored the ID loses the
  token.
* The way back to Terraform for a rotated token is lost, because the saved state holds the old
  value. The migration guide adds the policy only after the last batch.
* A consumer that reads the Secret only once fails after the grace period, at its next registration.
* If the new value is lost, a person has to revoke that token.

Review this decision if Buildkite adds a rotation of its own.

## Confirmation

* A test stops the operator after each step, and finds a valid token in the Secret each time.
* A test with a fake clock runs three rotations, and finds one valid token after each grace period.
