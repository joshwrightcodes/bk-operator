# Architecture decision records

An architecture decision record (ADR) holds one decision, its options, and its results. The target
design holds the mechanism.

## Format

The front matter has `status`, `date`, and `decision-makers`. The body has these sections: Summary,
Context, Options considered, Decision, Consequences, and Confirmation. Keep a record to about 100
lines.

* The file name is a four-digit number and an imperative phrase, in lowercase with dashes.
* A fact that can change has the date of its check.
* An assumption without a test links to its open question in the
  [requirements](../product/requirements.md#6-open-questions).

## Lifecycle

| Status | Meaning |
|---|---|
| `proposed` | In review. |
| `accepted` | The decision-maker approved it. Only the decision-maker sets this status. |
| `rejected` | The decision-maker refused it. |
| `superseded by ADR-NNNN` | A newer record replaces it. |

The decision of an accepted record does not change. A new record replaces it.

## Index

| ADR | Decision | Status |
|---|---|---|
| [ADR-0001](0001-build-a-native-operator.md) | Build a native operator with controller-runtime | proposed |
| [ADR-0002](0002-scope-kinds-by-owner-and-require-consent.md) | Scope kinds by owner, and require consent for shared objects | proposed |
| [ADR-0003](0003-read-in-batches-within-one-rate-budget.md) | Read in batches, within one rate budget | proposed |
| [ADR-0004](0004-prove-ownership-before-a-write.md) | Prove ownership before a write | proposed |
| [ADR-0005](0005-migrate-from-terraform-state-in-observe-only-mode.md) | Migrate from Terraform state, in observe-only mode | proposed |
