# Telemetry

The operator sends its metrics, traces, and logs through OpenTelemetry (OTLP). It serves no
Prometheus endpoint. The [target design](architecture/target-design.md#11-telemetry) gives the
reasons.

## Turn it on

The standard
[OpenTelemetry variables](https://opentelemetry.io/docs/specs/otel/configuration/sdk-environment-variables/)
configure the export. Set them in `env` of the operator chart:

```yaml
env:
  - name: OTEL_EXPORTER_OTLP_ENDPOINT
    value: http://collector.telemetry:4318
networkPolicy:
  extraEgress:
    - ports:
        - port: 4318
          protocol: TCP
```

* The export of a signal is off until a variable names an endpoint or an exporter for it. This
  differs from the OpenTelemetry default, which sends to `localhost`.
* The protocols are `http/protobuf`, the default, and `grpc`.
* The exporters are `otlp` and `none`. The operator does not start with another one.
* The operator always writes its logs to standard error too, as JSON lines.

## Metrics

| Metric | Unit | Attributes | Meaning |
|---|---|---|---|
| `bk_operator.resources` | resources | `k8s.resource.kind`, `reason` | The resources, by the reason of their condition `Synced`. The reason `Pending` means that the operator has not handled the resource yet. |
| `bk_operator.deletions.held` | resources | `k8s.resource.kind` | The deletions that wait for the hourly limit |
| `bk_operator.drift_check.age` | seconds | `k8s.resource.kind` | The age of the oldest drift check |
| `buildkite.client.requests` | requests | `buildkite.api`, `buildkite.class`, `status` | The requests to Buildkite. The status is `held` when the rate budget did not send the request. |
| `buildkite.client.points` | points | `buildkite.api`, `buildkite.class` | The GraphQL points that the requests used |
| `buildkite.allowance.limit` | requests or points | `buildkite.api`, `buildkite.scope` | The allowance of a period |
| `buildkite.allowance.remaining` | requests or points | `buildkite.api`, `buildkite.scope` | What is left of the allowance |

The export also has the metrics of controller-runtime. `controller_runtime_reconcile_total` counts
the reconciles, and `controller_runtime_reconcile_errors_total` counts the errors.

Two alerts cover the main failures: a low `buildkite.allowance.remaining`, and a
`bk_operator.drift_check.age` above two intervals. A third one on `bk_operator.deletions.held` gives
you time to stop a mass deletion.

## Traces and logs

Each reconcile is a trace with the name `reconcile <kind>`. It has a span for each wait in the rate
budget and for each request to Buildkite. A log record of a reconcile has the kind, the name, the
external ID, and the ID of the trace.

## Events

The operator records an event on the resource for each write to Buildkite, and for each new reason
of the condition `Synced`. The events of a cluster-scoped resource are in the namespace `default`.
