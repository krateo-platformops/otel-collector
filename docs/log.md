---
type: Log
title: otel-collector — log
description: Curated chronological history of the otel-collector distribution — forks, migrations, notable fixes.
resource: ghcr.io/krateo-platformops/otel-collector
tags: [observability, clickstack, otel]
timestamp: 2026-08-07T00:00:00Z
---

# Log

Curated history, newest first. Release notes live in GitHub Releases.

## 2026-12-17
- Added the core `otlpexporter` (v0.118.0, the same core version as the rest of the build) so a collector
  running this image can forward a copy of what it writes, Kubernetes objects as logs and cluster metrics,
  to another collector over OTLP/gRPC. The image still has no OTLP receiver: it sends OTLP, it does not
  accept it. No other component or version changed. The build links five more modules (`configgrpc`,
  `confignet`, `otelgrpc`, `go-grpc-compression`, the exporter itself), and the `replaces` floors hold.
- Raised the `golang.org/x/net` floor from v0.62.0 to v0.64.0, which clears GO-2026-7052 and GO-2026-7051
  (CPU exhaustion in `net/http2` trailer forwarding and in IDNA processing). It is carried the way the
  v0.62.0 floor was, as the `// indirect` requirement in the four local modules' `go.mod`, not in `replaces:`
  (those modules sit in the generated build's graph, so their requirement holds there). `x/sys`, `x/text`,
  `x/term` and, in one module, `x/crypto` moved with it. Drop the floor when a collector core bump
  brings x/net v0.64.0 or later on its own.
- GO-2026-7058 remains: unbounded zstd decoder window in `configgrpc` and `confighttp` `ServerConfig`. It is
  fixed only in those modules at v1.71.0, which belongs to a newer collector core, so it needs a core bump,
  which is a separate change. It was already present for `confighttp` before the exporter; the exporter adds
  `configgrpc` as a second module under the same advisory.

## 2026-11-24
- `k8sobjectsreceiver` no longer stops for good when one list fails. Restarting a watch lists first, and
  upstream v0.118.0 ended the loop on that list's error, so an API server restart at the wrong moment
  ended event collection until the pod was replaced, with the pod Ready and its last line
  `could not retrieve a resourceVersion`. Seen on a test cluster: 20 minutes without events. The fork's
  own 10-minute recycle adds a list, so it made this more likely. Every image since the fork has it.

## 2026-11-12
- Dependency update under collector core v0.118.0: grpc v1.83.2, OTel Go SDK v1.47.0, clickhouse-go
  v2.34.0, x/net v0.62.0, Go 1.26. Vendored `go.opentelemetry.io/contrib/config` as `contribconfig/`
  with a one-line patch, because the SDK bump otherwise exits at startup
  ([api.md](./api.md#fork-contribconfig)). Dropped the `go.mod` `replace` directives into
  `../../` paths that do not exist in this repo: they made `go mod download` fail, which turned
  `security / go` red for both forks on main.
- Cleared the findings `govulncheck` reported on the rebased build: Go 1.26.11 (GO-2026-6859),
  klauspost/compress v1.20.4 (GO-2026-6865) and andybalholm/brotli v1.2.8 (GO-2026-6888), all
  published after 2026-11-05, plus expr v1.17.8 and xpath v1.3.9, which `transformprocessor` and
  `filterprocessor` pull in through contrib `pkg/ottl` and `internal/filter`. No local module
  imports expr or xpath, so their floors sit in `replaces:` in `builder-config.yaml`.

## 2026-11-10
- `compositionresolver` also stamps `krateo.io/composition-name` and
  `krateo.io/composition-namespace` next to the id (new keys `name_label_key`,
  `namespace_label_key`; empty disables). They come from the same source as the id: the
  involvedObject's labels, or a root composition's own metadata. Compositions are named at the
  source, so the portal's events bell can link to `/compositions/<ns>/<name>` without listing
  every composition kind to map an id to a name. On krateo-057 every live object carrying a
  composition-id label also carries both labels.

## 2026-11-08
- Added `filterprocessor` so the `otel-collector-deployment` chart can drop `k8s.container.ready` for
  Job-owned pods. A completed Job's pod reads not-ready for as long as the pod object exists, which
  would fire a per-pod "not Ready" alert on every finished CronJob run (observability, per-pod
  readiness alert). The chart finds Job ownership with a narrow `k8sattributes` instance that adds
  only `k8s.job.name`.

## 2026-11-05
- Added `.github/workflows/test.yaml`, which runs `clickhouseexporter` and `compositionresolver`
  with `-race` and a floor on the number of tests run. Until now no workflow ran `go test`, so a
  green commit meant the code had not been tested, and the installer's pin gate refused 1.0.5.
- Added `transformprocessor` so the `otel-collector-deployment` chart can redact JWTs on the
  `k8sobjects` logs pipeline (#29, installer#394). Bodies from that receiver are nested maps,
  which `replace_pattern(body, ...)` leaves untouched, so the chart must target `body.string`.
  That accessor only converts a record to a string when the pattern matches.

## 2026-08-07
- Adopted the Krateo Documentation Standard (this bundle). The former
  `docs/{architecture,behavior,gotchas}.md` were re-derived against current source:
  `architecture.md` became [overview.md](./overview.md) (its "one custom component" framing
  and its `builder-config.yaml`/`Dockerfile` line references predated the two vendored
  forks and were corrected); `behavior.md`/`gotchas.md` moved to
  [internals/](./internals/behavior.md) with stale references fixed. Fork deltas vs
  upstream v0.118.0 are now documented in [api.md](./api.md).

## 2026-07 (≈ tag 1.0.2)
- **Forked `clickhouseexporter`** (PR #3): recreate the `otel_*` schema and retry once when
  an insert fails with `UNKNOWN_TABLE` (code 60) — i.e. ClickHouse was re-provisioned with a
  fresh DB while the collector kept running — instead of dropping telemetry until a manual
  restart. Gated by the existing `create_schema` option; upstream PR pending
  (needs re-implementation on upstream's refactored `driver.Conn` main).
- CI: `release-tag.yaml` build job moved to the shared reusable multi-platform
  `component-image-build.yaml` (PR #4).

## 2026-06
- **Forked `k8sobjectsreceiver`** (PR #2, KOS-1 #112 bug 2): the upstream v0.118.0 watch
  stalls silently (no error, no channel close) when the connection dies, hanging event
  ingestion forever. The fork recycles the watch every 10 minutes and re-establishes (rather
  than stops) on channel close.
- Org migration: all references re-pointed to `krateo-platformops`; security CI moved to the
  org reusable (git-mode gitleaks).
- Code-repo doc set added (PR #1): architecture/behavior/gotchas + llms.txt (now re-homed,
  see 2026-08-07).
- Split out of the former multi-image clickstack code repo into this single-image repo on
  the canonical Krateo CI; published image renamed `otelcol-krateo` →
  `krateo-otel-collector` repository path `ghcr.io/krateo-platformops/otel-collector`
  (the binary/dist name inside the image remains `otelcol-krateo`).

## Earlier (in-clickstack era)
- Upgraded the whole component set to OTel `v0.118.0` and re-enabled the metrics pipeline;
  dropped the deprecated `otelcol_version` OCB field.
- **`compositionresolver` processor introduced**, replacing the Krateo EventRouter: resolves
  `krateo.io/composition-id` from the event's involvedObject labels and stamps it on log
  records, with a UID-keyed TTL cache.
