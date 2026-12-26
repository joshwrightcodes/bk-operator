# Architecture decision records

An architecture decision record (ADR) holds one decision, its options, and its results. The target
design holds the mechanism.

## Format

The front matter has `status`, `date`, and `decision-makers`. The body has these sections: Summary,
Context, Goals and non-goals, Options considered, Decision, Consequences, and Confirmation. The
comparison table uses the names of the goals. Keep a record to about 100 lines.

* The file name is a four-digit number and an imperative phrase, in lowercase with dashes.
* A fact that can change has the date of its check.
* An assumption without a test links to its open question in the
  [requirements](../product/requirements.md#6-open-questions).
* A record refers only to earlier records.

## Conventions

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT", "SHOULD", "SHOULD NOT",
"RECOMMENDED", "NOT RECOMMENDED", "MAY", and "OPTIONAL" in these records are to be
interpreted as described in BCP 14 [RFC 2119] [RFC 8174] when, and only when, they appear in
all capitals, as shown here.

The records use these key words only for hard constraints that the decision sets.

## Lifecycle

| Status | Meaning |
|---|---|
| `proposed` | In review. |
| `accepted` | The decision-maker approved it. Only the decision-maker sets this status. |
| `rejected` | The decision-maker refused it. |
| `deprecated` | The decision no longer applies, and no record replaces it. |
| `superseded by ADR-NNNN` | A newer record replaces it. The newer record has `supersedes: ADR-NNNN`. |

The decision of an accepted record does not change. A new record replaces it.

## Index

| ADR | Decision | Status |
|---|---|---|
| [ADR-0001](0001-build-a-native-operator.md) | Build a native operator with controller-runtime | accepted |
| [ADR-0002](0002-scope-kinds-by-owner-and-require-consent.md) | Scope kinds by owner, and require consent for shared objects | accepted |
| [ADR-0003](0003-read-in-batches-within-one-rate-budget.md) | Read in batches, within one rate budget | accepted |
| [ADR-0004](0004-prove-ownership-before-a-write.md) | Prove ownership before a write | accepted |
| [ADR-0005](0005-migrate-from-terraform-state-in-observe-only-mode.md) | Migrate from Terraform state, in observe-only mode | accepted |
| [ADR-0006](0006-serve-one-organization-from-each-install.md) | Serve one organization from each install | accepted |
| [ADR-0007](0007-archive-or-delete-by-default-within-a-limit.md) | Archive or delete by default, within a limit | accepted |
| [ADR-0008](0008-install-the-definitions-from-their-own-chart.md) | Install the definitions from their own chart, and keep them | accepted |
| [ADR-0009](0009-rotate-cluster-tokens-in-place-with-an-overlap.md) | Rotate cluster tokens in place, with an overlap | accepted |
