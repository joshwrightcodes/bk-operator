# Development

## Set up

You need [mise](https://mise.jdx.dev/) 2026.11.1 or later. It installs every other tool at the
version of `mise.toml`:

```sh
mise trust
mise install
mise run check
```

The tasks `snapshot` and `smoke` also need Docker. `smoke` needs a host with cgroup v2, because the
kubelet refuses cgroup v1.

## Commands

`mise tasks` lists every task. These are the ones that you use most:

| Task | What it does |
|---|---|
| `mise run build` | Compile every package, and write the `bk-operator` binary |
| `mise run generate` | Write the deep copy code and the CRDs from the types of `api/` |
| `mise run test` | Run the unit tests |
| `mise run integration` | Run the integration tests against a real API server and etcd |
| `mise run coverage` | Run both, and fail below the coverage threshold |
| `mise run lint` | Run golangci-lint |
| `mise run check-deploy` | Check the Helm charts |
| `mise run snapshot` | Build the release archives and the image, without publishing |
| `mise run smoke` | Install the charts on a kind cluster |
| `mise run check` | Run the fast gates. CI also runs `check-generate`, `coverage`, `vuln`, `snapshot`, and `smoke`. |
| `mise run ci` | Run what the CI jobs run |

## Run the operator

The operator uses `KUBECONFIG`, then the service account of its pod, then `~/.kube/config`:

```sh
mise x -- go run ./cmd/bk-operator
```

`mise x -- go run ./cmd/bk-operator -help` lists the flags.

To look at an install in a cluster, keep the cluster of the smoke test:

```sh
KEEP=1 mise run smoke
export KUBECONFIG="$PWD/build/smoke.kubeconfig"
kubectl -n bk-operator get pods
kind delete cluster --name bk-operator-smoke
```

## Layout

| Path | Contents |
|---|---|
| `api/v1alpha1` | The API types, one file for each kind |
| `cmd/bk-operator` | The entry point: flags, version, and exit status |
| `internal/buildkite` | The Buildkite client: one transport with the rate budget, and the snapshot of the batched reads |
| `internal/operator` | The controller manager |
| `internal/repocheck` | Tests of the rules of the repository |
| `test/fakebuildkite` | The fake Buildkite API, one file for each family of objects |
| `test/integration` | Tests against a real API server, behind the `integration` build tag |
| `deploy/helm/bk-operator` | The chart of the operator |
| `deploy/helm/bk-operator-crds` | The chart of the CRDs, which `mise run generate` writes |
| `scripts` | The scripts behind the tasks |

## Generated files

Never edit `zz_generated.deepcopy.go` or the YAML files in `deploy/helm/bk-operator-crds/templates`,
and never merge a conflict in them by hand. Rebase, and run `mise run generate`.

`scripts/chart-crds.sh` changes each CRD after controller-gen writes it. It escapes `{{`, which Helm
would run, and it adds `helm.sh/resource-policy: keep`. Without that annotation, `helm uninstall`
deletes the CRDs, and Kubernetes then deletes every resource of those kinds.

## Kubernetes versions

`KUBERNETES_OLDEST` and `KUBERNETES_NEWEST` in `mise.toml` are the versions that the tests run on.
When Kubernetes ends the support of a minor version, change `KUBERNETES_OLDEST` and the
`kubeVersion` of the operator chart together.

## Update a tool

Change the version in `mise.toml`, run `mise lock`, and commit both files. When you update
controller-runtime in `go.mod`, update `setup-envtest` in `mise.toml` to the same version.
