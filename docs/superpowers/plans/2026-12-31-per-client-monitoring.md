# Per-Client Network Usage Monitoring Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show live upload/download bandwidth and monthly per-client usage (including UDPspeeder FEC overhead) in a provisioned Grafana dashboard.

**Architecture:** A small patch to the vendored UDPspeeder server writes per-tier JSON snapshots of per-connection original/wire byte counters and forwarding-socket endpoints. A new Go exporter joins those snapshots with wg-easy's `/metrics/json` (using the forwarding endpoint to attach the stable WireGuard public key), accumulates monotonic counters, and exposes Prometheus metrics. Prometheus stores history; provisioned Grafana shows live rates and monthly totals.

**Tech Stack:** C++ (vendored UDPspeeder, applied as a patch at image build), Go (standard library only), Prometheus, Grafana, Podman/Docker Compose.

**Spec:** `docs/superpowers/specs/2026-12-31-per-client-monitoring-design.md`

## Global Constraints

- Upload means client → server; download means server → client. Keep them separate everywhere.
- `wire` includes `original`; never sum layers as additive usage. Direct-WireGuard clients emit `wire == original` (zero FEC overhead).
- Traffic identity is keyed by wg-easy `publicKey` (`client_id`); current name/IP live in `llg_client_info`.
- UDPspeeder counters are UDP payload bytes; upload wire = `fec_to_normal.input_packet_size`, upload original = `fec_to_normal.output_packet_size`, download wire = `normal_to_fec.output_packet_size`, download original = `normal_to_fec.input_packet_size`.
- Best-effort accounting: exporter state is in-memory only; no durable state, no UDPspeeder flush-on-close. Poll interval 1s, snapshot stale threshold 5s, Prometheus scrape 5s, retention 400d.
- Grafana requires login; Prometheus and exporter are never published on host ports. Grafana joins `monitoring` and `proxy`; exporter joins `proxy` and `monitoring`; Prometheus joins `monitoring`.
- Pin images: `docker.io/prom/prometheus:v3.17.0`, `docker.io/grafana/grafana:13.4.1`, `golang:1.27-alpine`.
- Secrets live in gitignored `.env`; track `.env.example`. Do not change wg-easy's admin UI or existing client flow.
- Follow TDD for Go work; commit after each task.

## Review Focus

- Client idles/reconnects/switches tier mid-month: counters reset or endpoint changes; totals must stay monotonic and not double count. (Tests in Task 3.)
- Two devices share a public IP or a client's outer port changes: attribution must stay per-WireGuard-client via forwarding endpoint; unmatched connections must never be attributed. (Tests in Task 3.)
- Client renamed/deleted in wg-easy: history stays keyed by `client_id`; `client_info` shows the current name; deleted clients don't corrupt output. (Tests in Task 3/4.)
- wg-easy unreachable, token wrong, or a stats file corrupt/stale: exporter keeps serving last state without crashing, wiping counters, or doubling counts. (Tests in Task 3/5.)
- Direct-WireGuard peer vs UDPspeeder peer traffic on the same client: no double counting; direct overhead is zero. (Tests in Task 3.)

---

### Task 1: UDPspeeder stats snapshots

**Files:**
- Create: `udpspeeder/patches/0001-stats-export.patch`
- Modify: `udpspeeder/Dockerfile`
- Modify: `udpspeeder/container-start.sh`

**Interfaces:**
- Produces CLI option `--stats-file <path>` for `speederv2` server mode.
- Produces snapshot files `/run/udpspeeder/T0.json` … `T7.json`, written at most once per second via temp file + atomic rename:
```json
{
  "listen_port": 33820,
  "timestamp_ms": 1767225600000,
  "connections": [
    {
      "outer": "203.0.113.5:51820",
      "endpoints": ["172.20.0.3:41001"],
      "upload": {"original_bytes": 800, "wire_bytes": 1000},
      "download": {"original_bytes": 1500, "wire_bytes": 2000}
    }
  ]
}
```
- `upload` fields come from `conn_info.stat.fec_to_normal` (`wire_bytes = input_packet_size`, `original_bytes = output_packet_size`); `download` comes from `normal_to_fec` (`original_bytes = input_packet_size`, `wire_bytes = output_packet_size`).
- `endpoints` are `getsockname()` local endpoints of each conv's forwarding socket toward WireGuard (iterate `conv_manager.s.conv_to_data`, get fd via `fd_manager.to_fd(fd64)`).
- No stats file is written and no behavior changes when `--stats-file` is absent.

- [ ] **Step 1: Add the C++ instrumentation and generate the patch**

Extract `udpspeeder/udpspeeder-20261202.0.tar.gz` into `/tmp/opencode/udpspeeder-patch-src`. Add `stats_export.h`/`stats_export.cpp` (add to `SOURCES0` in `makefile`), parse `--stats-file` in `misc.cpp` (`process_arg` + help line in `main.cpp`), and start a 1s `ev_timer` in `tunnel_server_event_loop` when set. The timer serializes `conn_manager.mp` as shown above and atomically replaces `stats_file`. Save the unified diff against the extracted tree as `udpspeeder/patches/0001-stats-export.patch` (`diff -ruN` or `git diff --no-index`, paths relative to source root).

- [ ] **Step 2: Apply the patch, create stats dir, pass flag per tier**

In `udpspeeder/Dockerfile` build stage, install `patch`, copy `patches/0001-stats-export.patch`, apply with `patch -p1` after extracting the tarball. In the runtime stage create `/run/udpspeeder` owned by `udpspeeder:udpspeeder` (0755). In `container-start.sh`, `mkdir -p /run/udpspeeder` and append `--stats-file /run/udpspeeder/${name}.json` to the speederv2 command in `add_window`.

- [ ] **Step 3: Build and smoke-test the patched image**

Run:
```bash
podman build -t localhost/udpspeeder:test -f udpspeeder/Dockerfile udpspeeder
podman run --rm --entrypoint bash localhost/udpspeeder:test -c '
set -e
mkdir -p /tmp/stats
/usr/local/bin/speederv2 -s -l 127.0.0.1:41000 -r 127.0.0.1:41002 --mode 1 -f 1:1 --disable-obscure --mtu 1400 --stats-file /tmp/stats/T0.json >/tmp/server.log 2>&1 &
/usr/local/bin/speederv2 -c -l 127.0.0.1:41001 -r 127.0.0.1:41000 --mode 1 -f 1:1 --disable-obscure --mtu 1400 >/tmp/client.log 2>&1 &
sleep 1
printf hello > /dev/udp/127.0.0.1/41001
sleep 2
cat /tmp/stats/T0.json
'
```
Expected: exit 0; valid JSON with `"listen_port":41000`, at least one connection whose `endpoints` is non-empty and `upload.wire_bytes > 0`, `upload.original_bytes > 0`, `download` present.

- [ ] **Step 4: Commit**

```bash
git add udpspeeder/patches/0001-stats-export.patch udpspeeder/Dockerfile udpspeeder/container-start.sh
git commit -m "feat(udpspeeder): export per-connection traffic stats snapshots"
```

---

### Task 2: Exporter module, models, endpoint normalization

**Files:**
- Create: `monitoring/exporter/go.mod`
- Create: `monitoring/exporter/model.go`
- Create: `monitoring/exporter/endpoint.go`
- Test: `monitoring/exporter/endpoint_test.go`

**Interfaces:**
- `go.mod`: `module llg-exporter`, `go 1.23`, no dependencies.
- `model.go`:
```go
type WgEasyClient struct {
    Name        string  `json:"name"`
    IPv4Address string  `json:"ipv4Address"`
    IPv6Address string  `json:"ipv6Address"`
    PublicKey   string  `json:"publicKey"`
    Endpoint    *string `json:"endpoint"`
    TransferRx  *uint64 `json:"transferRx"`
    TransferTx  *uint64 `json:"transferTx"`
}
type WgEasyMetrics struct { Clients []WgEasyClient `json:"clients"` }
type StatsBytes struct {
    OriginalBytes uint64 `json:"original_bytes"`
    WireBytes     uint64 `json:"wire_bytes"`
}
type StatsConnection struct {
    Outer     string     `json:"outer"`
    Endpoints []string   `json:"endpoints"`
    Upload    StatsBytes `json:"upload"`
    Download  StatsBytes `json:"download"`
}
type StatsSnapshot struct {
    ListenPort  int               `json:"listen_port"`
    TimestampMs int64             `json:"timestamp_ms"`
    Connections []StatsConnection `json:"connections"`
}
```
- `endpoint.go`: `func normalizeEndpoint(raw string) (string, bool)` — parse `host:port` with `net.SplitHostPort`, parse host with `netip.ParseAddr`, unmap IPv4-mapped IPv6, return `net.JoinHostPort(addr.String(), port)` (IPv6 bracketed); return false for empty/invalid.

- [ ] **Step 1: Write failing tests**

`endpoint_test.go` table cases:
- `"172.20.0.3:41001"` → `"172.20.0.3:41001"`, true
- `"203.0.113.5:51820"` → same, true
- `"[fd00::2]:41001"` → `"[fd00::2]:41001"`, true
- `"[::ffff:172.20.0.3]:41001"` → `"172.20.0.3:41001"`, true
- `""`, `"not-an-endpoint"`, `"172.20.0.3"`, `"(none)"` → false

- [ ] **Step 2: Run tests to verify failure**

Run: `cd monitoring/exporter && go test ./...`
Expected: compile/undefined failures (`normalizeEndpoint` not defined).

- [ ] **Step 3: Implement `model.go` and `endpoint.go`**

Use only standard library.

- [ ] **Step 4: Run tests to verify pass**

Run: `cd monitoring/exporter && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add monitoring/exporter/go.mod monitoring/exporter/model.go monitoring/exporter/endpoint.go monitoring/exporter/endpoint_test.go
git commit -m "feat(exporter): add metric models and endpoint normalization"
```

---

### Task 3: Attribution and monotonic accumulation collector

**Files:**
- Create: `monitoring/exporter/collector.go`
- Test: `monitoring/exporter/collector_test.go`

**Interfaces:**
- `func NewCollector() *Collector`
- `func (c *Collector) Update(snapshots map[string]StatsSnapshot, wg WgEasyMetrics, now time.Time)` — snapshots keyed by tier (`T0`…`T7`). Ignores snapshots with `now.UnixMilli()-TimestampMs > 5000`. Logs rate-limited warnings (standard `log`) for unmatched/ambiguous connections.
- Internal state (same-package fields/methods used by renderer and tests):
  - `type counterKey struct { ClientID, Tier, Direction, Layer string }`
  - `type wgKey struct { ClientID, Direction, Layer string }`
  - `type ClientInfo struct { ClientName, IPv4, IPv6, Path string }` (`Path` is `"udpspeeder"` or `"wireguard"`)
  - `type Collector struct` with mutex-protected `udpCounters map[counterKey]uint64`, `wgCounters map[wgKey]uint64`, `info map[string]ClientInfo` plus private baseline maps.
- `Update` rules:
  1. Normalize all snapshot forwarding endpoints; build endpoint→(tier, connection) and client `PublicKey`/normalized endpoint index.
  2. Match each connection to the client whose normalized wg-easy endpoint is in the connection's `endpoints`. If none, or if one connection maps to multiple distinct client IDs, update its previous-counter baseline and discard its delta.
  3. Per connection key `(tier, outer)`: first time seen → store current counters as baseline, delta 0. Known connection → per counter field, if current < previous treat as reset (delta = current), else delta = current - previous; store current. Connections absent from current valid snapshots are removed from baseline state.
  4. Accumulate matched deltas into `udpspeeder` counters for all four `(direction upload|download, layer wire|original)` keys, creating zero entries for a newly matched connection.
  5. Always update wg-easy `transferRx/TransferTx` baselines per `client_id` (nil = 0; first observation baseline = current, delta 0; decrease = reset, delta = current). If the client's current path is `wireguard` (its endpoint did not match any current snapshot endpoint), accumulate upload = rx delta and download = tx delta into `wireguard` counters for both `wire` and `original` layers. Do not accumulate direct deltas for clients currently on `udpspeeder` path.
  6. Replace `info` with current wg-easy clients and their observed path; keep accumulated counters even if a client disappears from wg-easy.

- [ ] **Step 1: Write failing collector tests**

`collector_test.go` with helper fixtures for fresh `StatsSnapshot` (timestamp = `now.UnixMilli()`) and `WgEasyMetrics`. Cover:
- `TestCollectorMapsDirectionsAndLayers`: poll 1 establishes baseline (counters 0, info path `udpspeeder`); poll 2 increments upload original +80/wire +100 and download original +150/wire +200 → assert exact four `udpspeeder` counter values (upload wire 100, upload original 80, download wire 200, download original 150).
- `TestCollectorAccumulatesAcrossTierSwitch`: same client endpoint moves from T0 connection to T1 connection across polls; assert totals per tier and sum by client equal actual increments, no double count.
- `TestCollectorHandlesConnectionResetAndReconnect`: counters decrease for known `(tier, outer)`; assert delta equals new current value and total keeps prior history plus new value. Also absent connection then reappears → new baseline (delta 0) and no loss/double count.
- `TestCollectorSkipsUnmatchedConnection`: connection endpoint not matching any client → no client counters; later endpoint matches client → previously unmatched bytes not counted, subsequent deltas counted.
- `TestCollectorDirectPathEqualsWireAndOriginal`: client endpoint public IP not matching stats; poll 2 rx +300, tx +500 → `wireguard` upload wire=original=300, download wire=original=500; info path `wireguard`; no udpspeeder counters; when endpoint later matches a udpspeeder connection, wg deltas are not added to direct path.
- `TestCollectorDoesNotDoubleCountUDPspeederClientOnDirectPath`: UDPspeeder-matched client with both stats and wg transfer increments → only `udpspeeder` counters present; no `wireguard` counters.
- `TestCollectorRenameKeepsClientIDHistory`: same public key renamed between polls; counter totals unchanged and `info` carries new name.
- `TestCollectorRemovedClientKeepsCountersButNotInfo`: poll with a client, then poll with empty wg-easy clients; accumulated counters remain, `info` has no entry for the client.
- `TestCollectorIgnoresStaleSnapshot`: snapshot older than 5s produces no counters/info path does not use it.
- `TestCollectorAmbiguousConnectionNotAttributed`: one connection endpoints matching two different client IDs → no counters for either.

- [ ] **Step 2: Run tests to verify failure**

Run: `cd monitoring/exporter && go test ./...`
Expected: compile failure (`Collector` undefined).

- [ ] **Step 3: Implement `collector.go`**

Follow the rules above. Keep baseline maps separate from accumulated counter maps.

- [ ] **Step 4: Run tests to verify pass**

Run: `cd monitoring/exporter && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add monitoring/exporter/collector.go monitoring/exporter/collector_test.go
git commit -m "feat(exporter): attribute udpspeeder stats to wg-easy clients and accumulate counters"
```

---

### Task 4: Prometheus text renderer

**Files:**
- Create: `monitoring/exporter/render.go`
- Test: `monitoring/exporter/render_test.go`

**Interfaces:**
- `func (c *Collector) RenderPrometheus() string` returns Prometheus text format (`text/plain; version=0.0.4`), deterministic ordering.
- Exact metric names/labels:
  - `llg_udpspeeder_bytes_total{client_id="",tier="",direction="",layer=""}` counter
  - `llg_wireguard_bytes_total{client_id="",direction="",layer=""}` counter
  - `llg_client_info{client_id="",client_name="",ipv4="",ipv6="",path=""}` gauge value `1`
- Include `# HELP` and `# TYPE` lines; escape label values (`\`→`\\`, `"`→`\"`, newline→`\n`).

- [ ] **Step 1: Write failing renderer tests**

`render_test.go`:
- `TestRenderPrometheusFormatsSeries`: build collector state via `Update`; assert output contains exact lines:
  - `llg_client_info{client_id="key-udp",client_name="Phone",ipv4="10.42.42.2",ipv6="fd00::2",path="udpspeeder"} 1`
  - `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="upload",layer="wire"} 100`
  - `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="upload",layer="original"} 80`
  - `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="download",layer="wire"} 200`
  - `llg_udpspeeder_bytes_total{client_id="key-udp",tier="T0",direction="download",layer="original"} 150`
- `TestRenderPrometheusDirectSeries`: direct client has both `wire` and `original` `llg_wireguard_bytes_total` lines with equal values and `path="wireguard"`.
- `TestRenderPrometheusEscapesLabelValues`: client name `a"b\c` and newline; assert escaped output and no raw newline inside label.
- `TestRenderPrometheusEmptyState`: output has HELP/TYPE headers and valid structure, no NaN/panics.

- [ ] **Step 2: Run tests to verify failure**

Run: `cd monitoring/exporter && go test ./...`
Expected: compile failure (`RenderPrometheus` undefined).

- [ ] **Step 3: Implement `render.go`**

Sort series within each metric family; render one line per series.

- [ ] **Step 4: Run tests to verify pass**

Run: `cd monitoring/exporter && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add monitoring/exporter/render.go monitoring/exporter/render_test.go
git commit -m "feat(exporter): render Prometheus metrics"
```

---

### Task 5: Exporter runtime and container image

**Files:**
- Create: `monitoring/exporter/main.go`
- Create: `monitoring/exporter/main_test.go`
- Create: `monitoring/exporter/Dockerfile`

**Interfaces:**
- `func fetchWgEasy(ctx context.Context, client *http.Client, baseURL, token string) (WgEasyMetrics, error)` — `GET {baseURL}/metrics/json` with `Authorization: Bearer <token>`, 5s timeout context, require HTTP 200, JSON decode.
- `func readSnapshots(dir string, now time.Time) map[string]StatsSnapshot` — read regular files matching `^T[0-7]\.json$`; skip unreadable/invalid/stale (`>5s`) files; key by tier filename stem.
- `func pollOnce(ctx context.Context, client *http.Client, baseURL, token, statsDir string, c *Collector, now time.Time) error` — calls `fetchWgEasy`; on error returns it without calling `Update`; on success calls `c.Update(readSnapshots(statsDir, now), wg, now)`.
- `func metricsHandler(c *Collector) http.Handler` — `/metrics` returns `Content-Type: text/plain; version=0.0.4; charset=utf-8` and `RenderPrometheus()`; `/healthz` returns 200 `ok`.
- Env config: `WG_EASY_URL` (default `http://wg-easy:51821`), `WG_EASY_METRICS_TOKEN` (required), `STATS_DIR` (default `/run/udpspeeder`), `LISTEN_ADDR` (default `:9101`), `POLL_INTERVAL` (duration, default `1s`).
- Poll loop: immediate poll then ticker; on wg-easy fetch error log and skip `Update` (previous metrics state stays); on success `collector.Update(readSnapshots(...), wg, time.Now())`. Graceful shutdown on SIGINT/SIGTERM.
- Dockerfile: multi-stage `golang:1.27-alpine` → `scratch`; `CGO_ENABLED=0 go build -o /exporter .`; `USER 65532:65532`; `EXPOSE 9101`; entrypoint `/exporter`.

- [ ] **Step 1: Write failing runtime tests**

`main_test.go`:
- `TestFetchWgEasySendsBearerAndDecodes`: `httptest.NewServer` asserts `Authorization: Bearer secret` and returns fixture from spec; assert decoded name/publicKey/endpoint/transfer values, including `null` endpoint/transfer.
- `TestFetchWgEasyErrorsOnNon200AndInvalidJSON`: returns errors.
- `TestPollOnceKeepsStateOnFetchError`: seed collector via `Update`, then `pollOnce` against a 500-returning server; returns error and collector's rendered metrics are unchanged.
- `TestReadSnapshotsFiltersTiersAndStaleOrInvalid`: temp dir with valid `T0.json`, stale `T1.json`, invalid JSON `T2.json`, `notes.json`; assert only `T0` returned.
- `TestMetricsHandlerAndHealthz`: GET `/metrics` returns 200, correct Content-Type, body includes metric header; GET `/healthz` returns 200 `ok`.

- [ ] **Step 2: Run tests to verify failure**

Run: `cd monitoring/exporter && go test ./...`
Expected: compile failure (`fetchWgEasy`, `readSnapshots`, `metricsHandler` undefined).

- [ ] **Step 3: Implement `main.go` and `Dockerfile`**

Use standard library only. Do not log the token.

- [ ] **Step 4: Run tests and build image**

Run:
```bash
cd monitoring/exporter && go test ./... && CGO_ENABLED=0 go build -o /tmp/llg-exporter .
cd /home/snake/Projects/llg-server && podman build -t localhost/llg-exporter:test monitoring/exporter
```
Expected: tests PASS; image builds.

- [ ] **Step 5: Commit**

```bash
git add monitoring/exporter/main.go monitoring/exporter/main_test.go monitoring/exporter/Dockerfile
git commit -m "feat(exporter): poll wg-easy and stats snapshots, serve metrics"
```

---

### Task 6: Compose integration, Prometheus config, Grafana provisioning plumbing

**Files:**
- Create: `.env.example`
- Create: `monitoring/prometheus/prometheus.yml`
- Create: `monitoring/grafana/provisioning/datasources/prometheus.yml`
- Create: `monitoring/grafana/provisioning/dashboards/dashboards.yml`
- Modify: `docker-compose.yml`

**Interfaces:**
- `exporter` service: `build: {context: ./monitoring/exporter, dockerfile: Dockerfile}`, `image: localhost/llg-exporter:20261231.0`, container `llg-exporter`, `restart: unless-stopped`, `depends_on: [wg-easy, udpspeeder]`, env `WG_EASY_URL=http://wg-easy:51821`, `WG_EASY_METRICS_TOKEN=${WG_EASY_METRICS_TOKEN:?set WG_EASY_METRICS_TOKEN in .env}`, `STATS_DIR=/run/udpspeeder`, `LISTEN_ADDR=:9101`, `POLL_INTERVAL=1s`; volume `udpspeeder_stats:/run/udpspeeder:ro`; networks `[proxy, monitoring]`.
- `prometheus` service: `image: docker.io/prom/prometheus:v3.17.0`, container `llg-prometheus`, command `--config.file=/etc/prometheus/prometheus.yml --storage.tsdb.path=/prometheus --storage.tsdb.retention.time=400d`; mounts `./monitoring/prometheus/prometheus.yml:/etc/prometheus/prometheus.yml:ro`, `prometheus_data:/prometheus`; networks `[monitoring]`; no ports.
- `grafana` service: `image: docker.io/grafana/grafana:13.4.1`, container `llg-grafana`, restart unless-stopped, depends_on prometheus, env `GF_SECURITY_ADMIN_USER=${GRAFANA_ADMIN_USER:-admin}`, `GF_SECURITY_ADMIN_PASSWORD=${GRAFANA_ADMIN_PASSWORD:?set GRAFANA_ADMIN_PASSWORD in .env}`, `GF_USERS_ALLOW_SIGN_UP=false`, `GF_AUTH_ANONYMOUS_ENABLED=false`; mounts provisioning ro + dashboards dir ro + `grafana_data:/var/lib/grafana`; networks `[monitoring, proxy]`; no ports.
- `udpspeeder` service adds mount `udpspeeder_stats:/run/udpspeeder`.
- Top-level networks add `monitoring: {driver: bridge}`; volumes add `udpspeeder_stats:`, `prometheus_data:`, `grafana_data:`.
- `prometheus.yml`: `global.scrape_interval: 5s`; scrape job `llg-exporter` target `exporter:9101`, path `/metrics`, `scrape_interval: 5s`.
- Grafana datasource yml: apiVersion 1, datasource `Prometheus`, uid `prometheus`, type prometheus, access proxy, url `http://prometheus:9090`, isDefault true.
- Dashboard provider yml: apiVersion 1, provider folder `LLG`, type file, disableDeletion true, allowUiUpdates false, options path `/var/lib/grafana/dashboards`.
- `.env.example`: `WG_EASY_METRICS_TOKEN=change-me`, `GRAFANA_ADMIN_USER=admin`, `GRAFANA_ADMIN_PASSWORD=change-me`.

- [ ] **Step 1: Write the compose and provisioning files**

Add services/network/volumes as above; keep existing wg-easy/udpspeeder definitions otherwise unchanged.

- [ ] **Step 2: Validate compose and configs**

Run:
```bash
podman compose --env-file .env.example config >/dev/null
podman run --rm -v "$PWD/monitoring/prometheus/prometheus.yml:/etc/prometheus/prometheus.yml:ro" docker.io/prom/prometheus:v3.17.0 promtool check config /etc/prometheus/prometheus.yml
```
Expected: compose config exits 0; promtool prints `SUCCESS`.

- [ ] **Step 3: Commit**

```bash
git add .env.example docker-compose.yml monitoring/prometheus/prometheus.yml monitoring/grafana/provisioning
git commit -m "feat(monitoring): wire exporter, Prometheus and Grafana into compose"
```

---

### Task 7: Grafana dashboard

**Files:**
- Create: `monitoring/grafana/dashboards/llg-client-usage.json`

**Interfaces:**
- Dashboard `uid: "llg-client-usage"`, title `LLG Client Usage`, timezone `browser`, refresh `5s`, default time `from: "now/M"`, `to: "now"`.
- Six panels. Metric selector helper (conceptually) is `{__name__=~"llg_udpspeeder_bytes_total|llg_wireguard_bytes_total", layer="...", direction="..."}`. Exact target expressions:
  - Panel 1 "Live upload bandwidth" (`timeseries`, unit `Bps`, legend `{{client_name}}`), two targets:
    - wire: `sum by (client_id, client_name) (rate({__name__=~"llg_udpspeeder_bytes_total|llg_wireguard_bytes_total", layer="wire", direction="upload"}[1m]) * on(client_id) group_left(client_name) llg_client_info)`
    - original: same with `layer="original"`
  - Panel 2 "Live download bandwidth" (`timeseries`, unit `Bps`), same two targets with `direction="download"`.
  - Panel 3 "Monthly download by client" (`table`, unit `bytes`, instant query, format `table`):
    `sum by (client_id, client_name) (increase({__name__=~"llg_udpspeeder_bytes_total|llg_wireguard_bytes_total", layer="wire", direction="download"}[$__range]) * on(client_id) group_left(client_name) llg_client_info)`
  - Panel 4 "Monthly upload by client" (`table`, unit `bytes`, instant query, format `table`): same with `direction="upload"`.
  - Panel 5 "Monthly FEC overhead — upload" (`table`, unit `bytes`, instant query, format `table`):
    `sum by (client_id, client_name) ((increase({__name__=~"llg_udpspeeder_bytes_total|llg_wireguard_bytes_total", layer="wire", direction="upload"}[$__range]) - increase({__name__=~"llg_udpspeeder_bytes_total|llg_wireguard_bytes_total", layer="original", direction="upload"}[$__range])) * on(client_id) group_left(client_name) llg_client_info)`
  - Panel 6 "Monthly FEC overhead — download": same with `direction="download"`.
- Datasource uid `prometheus`; panel titles explicitly label upload (client → server) and download (server → client). Direct-WireGuard clients are included by the metric-name regex and have zero overhead because their wire and original values are equal.

- [ ] **Step 1: Write the provisioned dashboard JSON**

Use Grafana classic dashboard schema compatible with Grafana 13 (`schemaVersion` accepted by 13.4.1), panels laid out in a grid; tables use instant queries and show client name plus value.

- [ ] **Step 2: Validate JSON and required queries**

Run:
```bash
jq -e '.uid == "llg-client-usage" and (.panels | length) == 6' monitoring/grafana/dashboards/llg-client-usage.json
jq -r '.panels[].targets[].expr' monitoring/grafana/dashboards/llg-client-usage.json | grep -c 'llg_udpspeeder_bytes_total|llg_wireguard_bytes_total'
```
Expected: first command exits 0; second prints `8` (two live panels × 2 targets + four monthly panels × 1).

- [ ] **Step 3: Commit**

```bash
git add monitoring/grafana/dashboards/llg-client-usage.json
git commit -m "feat(monitoring): add Grafana client usage dashboard"
```

---

### Task 8: Documentation and final verification

**Files:**
- Modify: `README.md`

**Interfaces:**
- Update Layout to list `monitoring/exporter/`, `monitoring/prometheus/`, `monitoring/grafana/`, and the new volumes (`udpspeeder_stats`, `prometheus_data`, `grafana_data`).
- Add `## Monitoring` section covering:
  1. In wg-easy Admin Panel → General → Metrics: enable JSON metrics and set Bearer Password equal to `WG_EASY_METRICS_TOKEN`.
  2. Copy `.env.example` to `.env`, set token and Grafana admin credentials.
  3. `podman compose up -d --build`.
  4. Add nginx-proxy-manager proxy host for `grafana:3000` over HTTPS (same approach as wg-easy admin UI); login with Grafana admin credentials.
  5. Metrics meaning: upload client → server, download server → client; `wire` includes FEC, `original` is inner, overhead = `wire - original`; direct-WireGuard clients have wire == original; UDP payload bytes only (not outer IP/UDP headers).
  6. Monthly totals: default dashboard range is current calendar month; change Grafana time range to view past months; 400-day retention (current + 13 months).
  7. Best-effort caveat: exporter state is in-memory; small gaps possible on exporter/UDPspeeder outage or restart; totals are not durable across outages.
  8. Security: Prometheus and exporter are internal-only; Grafana login required and reachable only via proxy network.
  9. Post-deploy check: confirm Prometheus target `llg-exporter` is up, generate traffic from a client, and confirm live upload/download are not swapped and wire volume is >= original for UDPspeeder clients.

- [ ] **Step 1: Update README**

Write the sections above without exposing any real secrets.

- [ ] **Step 2: Run full validation**

Run:
```bash
cd /home/snake/Projects/llg-server/monitoring/exporter && go test ./...
cd /home/snake/Projects/llg-server && podman compose --env-file .env.example config >/dev/null
podman build -t localhost/llg-exporter:test monitoring/exporter
podman build -t localhost/udpspeeder:test -f udpspeeder/Dockerfile udpspeeder
jq -e '.uid == "llg-client-usage" and (.panels | length) == 6' monitoring/grafana/dashboards/llg-client-usage.json
git diff --check
```
Expected: all commands exit 0; Go tests PASS.

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs: document per-client monitoring stack"
```
