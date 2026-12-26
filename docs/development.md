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
| `mise run smoke` | Run the life of a resource on a kind cluster. `mise run smoke oldest` uses the oldest Kubernetes version. |
| `mise run check` | Run the fast gates. CI also runs `check-generate`, `coverage`, `vuln`, `snapshot`, and `smoke`. |
| `mise run ci` | Run what the CI jobs run |

## Run the operator

The operator uses `KUBECONFIG`, then the service account of its pod, then `~/.kube/config`:

```sh
kubectl apply -f deploy/helm/bk-operator-crds/templates
mise x -- go run ./cmd/bk-operator -namespace default -settings settings.yaml -token-file token
```

`settings.yaml` has the same keys as the values of the chart, and only `organization` is required.
The operator changes real objects of that organization.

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
| `internal/operator` | The controller manager, and the wiring of the other packages |
| `internal/controller` | The reconciler that every kind shares |
| `internal/kinds` | The adapter of each kind, one file for each |
| `internal/buildkite` | The Buildkite client, the rate budget, and the batched reads |
| `internal/settings` | The install settings |
| `internal/ledger` | The records of the install: its organization, and its deletions of the last hour |
| `internal/telemetry` | The export through OpenTelemetry |
| `internal/repocheck` | Tests of the rules of the repository |
| `test/fakebuildkite` | The fake Buildkite API, one file for each family of objects |
| `test/integration` | Tests against a real API server, behind the `integration` build tag |
| `test/fakebuildkite` | The Buildkite API in memory, which the tests use |
| `test/smoke` | What the smoke test adds to its cluster |
| `deploy/helm/bk-operator` | The chart of the operator |
| `deploy/helm/bk-operator-crds` | The chart of the CRDs, which `mise run generate` writes |
| `scripts` | The scripts behind the tasks |

## Add a kind

`Cluster` is the example to copy. The shared reconciler owns the finalizer, the conditions, the
references, the adoption, the creates, and the deletions, so a kind only maps fields and calls the
API.

1. Write the types in `api/v1alpha1/<kind>_types.go`. Put `ManagementSpec` in the spec and
   `ManagedStatus` in the status, and add the methods of `controller.Resource`. A shared kind also
   has `Consent`. An optional field is a pointer without a default, because the operator must not
   manage a field that the spec leaves out. Then run `mise run generate`.
2. Write the adapter in `internal/kinds/<kind>.go`, and add it to `kinds.Add`. An adapter returns
   each error of the client unchanged, and `Create` sends its request once.
3. Add the family of objects to `test/fakebuildkite`.
4. Add the kind to the roles in `deploy/helm/bk-operator/templates/rbac.yaml`.
5. Test the life of the kind in `test/integration`. The rules of the shared reconciler have their
   tests in `internal/controller`.
6. Write the reference page in `docs/kinds`.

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
