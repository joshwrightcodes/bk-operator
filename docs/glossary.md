# Glossary

The linked document is the authority for each term. When this page and that document differ, this
page needs a correction.

## Terms

| Term | Meaning in this project | Defined in |
|---|---|---|
| Adoption | The takeover of a Buildkite object that already exists, by a resource that names its external ID. | [Target design](architecture/target-design.md), section 5.3 |
| Consent | The list of namespaces that a cluster-scoped resource, or a signing key of the install, lets use it. | [Target design](architecture/target-design.md), section 6 |
| Claim | The entry that one resource holds in memory for an external ID or a key, so that no other resource uses it. | [Target design](architecture/target-design.md), section 5.1 |
| Drift | A difference between the spec of a resource and the object in Buildkite. | [Target design](architecture/target-design.md), section 5.4 |
| External ID | The ID that Buildkite gives to an object. | [Target design](architecture/target-design.md), section 4 |
| Kind | One type of custom resource, such as `Pipeline`. | [Target design](architecture/target-design.md), section 3 |
| Observe-only | The management policy under which the operator reads Buildkite and writes nothing to it. | [Target design](architecture/target-design.md), section 5.5 |
| One-time value | A secret that Buildkite returns only when it creates the object, such as an agent token. | [Target design](architecture/target-design.md), section 7 |
| Orphan | The deletion policy that leaves the Buildkite object in place. | [Target design](architecture/target-design.md), section 5.6 |
| Settings kind | A kind for settings that always exist in the organization, so nothing creates or deletes them. | [Target design](architecture/target-design.md), section 3 |
| Terraform provider | The [Buildkite Terraform provider](https://github.com/buildkite/terraform-provider-buildkite). | [Product requirements](product/requirements.md), section 1 |

## Identifier families

| Family | Meaning | Defined in |
|---|---|---|
| `PR-nnn` | A product requirement | [Product requirements](product/requirements.md) |
| `ADR-nnnn` | An architecture decision record | [Decision records](adrs/README.md) |
| `Q-nn` | An open question or an untested assumption | [Product requirements](product/requirements.md), section 6 |
