# bk-operator

A Kubernetes operator that manages the pipelines, clusters, teams, and settings of a Buildkite
organization as custom resources.

> [!NOTE]
> This project is at an early stage. The operator starts and serves its probes, but it manages no
> Buildkite object yet. There is no release.

The aim is to cover every resource of the
[Buildkite Terraform provider](https://github.com/buildkite/terraform-provider-buildkite), and to
give organizations that use the provider a way to migrate.

bk-operator is not an official Buildkite project. To run Buildkite jobs on Kubernetes, see
[agent-stack-k8s](https://github.com/buildkite/agent-stack-k8s).

## Contribute

[CONTRIBUTING.md](CONTRIBUTING.md) gives the process, and the
[development guide](docs/development.md) gives the set-up and the commands.

Report a vulnerability in private, as [SECURITY.md](SECURITY.md) says.

## Licence

[MIT](LICENSE)
