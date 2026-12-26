# Documents

These documents decide what bk-operator does, and the code follows them. A change of behaviour
starts in the requirements. A change of approach starts in a decision record.

Every document of this table is a proposal until the maintainers accept it.

| Document | Question that it answers |
|---|---|
| [Product requirements](product/requirements.md) | What does the operator do, and for whom? |
| [Decision records](adrs/README.md) | Why did the project choose this approach? |
| [Target design](architecture/target-design.md) | How does the operator work? |
| [Glossary](glossary.md) | What does a term or an identifier mean? |

Read them in that order. Sections 1 to 4 of the requirements are enough for a first look.

These guides are for a person who runs the operator:

| Guide | Contents |
|---|---|
| [Install](install.md) | The two charts, the credential, and the first resource |
| [Telemetry](telemetry.md) | The export of metrics, traces, and logs |
| [Cluster](kinds/cluster.md) | The reference page of the kind `Cluster` |
