# Per-client network usage monitoring — design

Date: 2026-12-31
Status: approved approach, builder-reviewed

## Intent

Give the LLG server operator a Grafana dashboard showing:

- **Live** upload and download bandwidth for every WireGuard client.
- **Historical calendar-month totals** of upload and download volume per client,
  kept for the current month plus at least 12 previous months.
- Usage as it actually crosses the server's network edge, **including the
  UDPspeeder FEC/parity overhead**, with the original (inner) volume available
  as a breakdown so FEC overhead can be seen separately.

"Client" means a wg-easy client / WireGuard peer, identified by its stable
public key and shown by its current wg-easy name. Upload means client → server.
Download means server → client. These must always be distinguishable.

## Goals

- Count real outer UDP payload bytes per client in both directions on the
  UDPspeeder path (ports 33820–33827), where FEC is added.
- Also count the original inner volume per client, so `wire - original` exposes
  FEC overhead.
- Include direct-WireGuard clients (no UDPspeeder/FEC path) in the same
  dashboard, using wg-easy's per-peer counters.
- Store enough history for calendar-month totals and show them in a provisioned
  Grafana dashboard with live rates and monthly totals.
- Integrate into the existing Podman/Docker Compose stack, and keep metrics
  internal and dashboards authenticated.
- Survive UDPspeeder connection churn (idle cleanup, client reconnects, changed
  public IP/port) in the exporter's running accumulator.

## Non-goals

- Quota enforcement, billing, or alerting.
- Packet loss, latency, or per-game monitoring.
- Replacing or modifying wg-easy's admin UI.
- Guaranteed completeness of usage totals across exporter/source outages or
  restarts (best-effort accounting is accepted; see below).
- Per-WireGuard-protocol overhead accounting beyond UDPspeeder's UDP payload
  bytes (outer IP/UDP headers are not included in the counters).
- Accounting by public IP (devices behind one NAT must remain distinct clients).

## Anti-goals / failure conditions

- Summing wire and original bytes as additive usage: `wire` already includes the
  original traffic; `original` is only a breakdown.
- Silently attributing an unmapped UDPspeeder connection to the wrong client.
  Unmatched connections are logged and not counted for any client.
- Exposing Prometheus or the exporter publicly, or exposing Grafana without
  authentication.
- Parsing tmux/log output for traffic accounting.

## Constraints and findings

- `udpspeeder` runs eight `speederv2` server processes (T0–T7) in one container.
  Each tracks per outer UDP connection (`address_t`, the client public
  `IP:port`) cumulative stats in both directions:
  - upload (client → server): `fec_to_normal.input_*` = wire bytes received,
    `fec_to_normal.output_*` = original bytes delivered;
  - download (server → client): `normal_to_fec.input_*` = original bytes
    received from WireGuard, `normal_to_fec.output_*` = wire bytes sent.
  These count UDP payload bytes, including FEC packets.
- Each UDPspeeder connection creates connected forwarding socket(s) toward
  wg-easy. wg-easy sees those socket endpoints as the WireGuard peer endpoint.
- wg-easy v15 `/metrics/json` (enabled separately in Admin Panel → General →
  Metrics, using the shared metrics Bearer Password) returns each client's
  `name`, `enabled`, `ipv4Address`, `ipv6Address`, `publicKey`, `endpoint`,
  `latestHandshakeAt`, `transferRx`, `transferTx`.
  `transferRx` = client upload, `transferTx` = client download.
- The repository already builds UDPspeeder from its vendored source tarball, so
  a small, maintained patch is acceptable.
- `proxy` is the existing external network used by nginx-proxy-manager for
  admin access. Persistent WireGuard state and `.env` are not committed.

## Approaches considered

1. **wg-easy metrics only** — rejected: counts only inner WireGuard traffic and
   misses UDPspeeder FEC overhead.
2. **Parse `--report` tmux/log output** — rejected: fragile, lacks client
   identity forwarding-socket mapping, conflates clients behind NAT.
3. **Custom collector and custom Grafana-style dashboard** — rejected in favour
   of real Grafana for charting, history browsing, and less UI code to maintain.
4. **Chosen: instrumented UDPspeeder + small exporter + Prometheus + Grafana.**
   The patch exposes per-connection counters and forwarding-socket endpoints; a
   small exporter joins that with wg-easy JSON to attach stable client identity,
   accumulates monotonic counters, and exposes Prometheus metrics for Grafana.

## Design

### Component overview

```
udpspeeder (T0..T7, patched speederv2)
   │ writes per-connection JSON snapshots to shared volume
   ▼
exporter  ──polls /metrics/json (Bearer token)──►  wg-easy
   │ exposes /metrics
   ▼
Prometheus (5s scrape, ~400d retention)
   │
   ▼
Grafana (provisioned datasource + dashboard, login required)
```

All monitoring containers live in `docker-compose.yml` (stack name
`LossLessGaming`).

### 1. UDPspeeder stats patch

- Apply a small patch to the vendored speederv2 source during the Docker image
  build (keep the upstream tarball; add a patch file in the repo), enabled by a
  new optional CLI flag passed from `container-start.sh` for each tier, e.g.
  `--stats-file /run/udpspeeder/<port>.json`.
- Each server process writes a JSON snapshot at most once per second, using
  write-to-temp + atomic rename, containing:
  - listen port / tier identifier and snapshot timestamp;
  - for each active outer connection: outer client address string, cumulative
    upload/download original and wire packet/byte counters, and the local
    `ip:port` endpoint(s) of its forwarding socket(s) toward WireGuard (looked
    up with `getsockname()` on each conv's socket).
- With the flag omitted, behaviour is unchanged.
- Mount a shared named volume (e.g. `udpspeeder_stats`) at `/run/udpspeeder` in
  `udpspeeder`; mount it read-only in the exporter.

### 2. Exporter service

New small service under `monitoring/exporter/`, built as a static binary
container (Go is proposed: no runtime dependencies, small footprint).

- Configuration via environment: wg-easy base URL (`http://wg-easy:51821`),
  bearer token, stats directory, listen address (`0.0.0.0:9101`).
- Every ~1s: read all tier stats files and fetch wg-easy `/metrics/json`.
- **Attribution:** for each UDPspeeder connection, match its forwarding socket
  endpoint(s) against wg-easy client `endpoint` values. The matched client's
  `publicKey` is the stable `client_id`; name/IPv4/IPv6 are current display
  labels. Unmatched connections are logged (rate-limited) and skipped.
  Assumption: one active outer UDPspeeder connection corresponds to one
  WireGuard peer. If multiple tiers/connections map to one client, sum them.
- **Monotonic accumulation (best-effort):** UDPspeeder counters reset when a
  connection is cleaned up/recreated. The exporter tracks per-connection
  previous values in memory, adds positive deltas (starting from zero on a
  new/recreated connection) into per-client cumulative counters, so Prometheus
  sees only monotonic counters while the exporter runs. Exporter state is
  intentionally in-memory only. An exporter outage/restart or a connection
  cleaned up during an outage can leave a small gap (up to about one snapshot
  interval, or traffic accumulated while the exporter was down), which is
  accepted for now: best-effort totals, no durable exporter state and no
  flush-on-close requirement in the UDPspeeder patch. Exporter restart resets
  its counters, which Prometheus handles as a counter reset without losing
  earlier history.
- **Paths:** clients observed via UDPspeeder endpoints are `udpspeeder` path.
  Clients whose wg-easy endpoint is not a UDPspeeder forwarding endpoint use
  `wireguard` direct path, with upload = `transferRx` delta and download =
  `transferTx` delta (also accumulated monotonically). A client is not counted
  on both paths simultaneously. Direct-path clients have no UDPspeeder/FEC
  layer, so their `wire` and `original` layers are equal (zero FEC overhead).
- **Prometheus output** (example metric names; final naming can be settled in
  implementation):
  - `llg_udpspeeder_bytes_total{client_id, tier, direction, layer}` counter,
    where `tier` is T0–T7, `direction` is `upload|download`, and `layer` is
    `wire|original`.
  - `llg_wireguard_bytes_total{client_id, direction, layer}` counter for
    direct-path clients (upload = transferRx delta, download = transferTx
    delta), emitted with equal `wire` and `original` values.
  - `llg_client_info{client_id, client_name, ipv4, ipv6, path}` gauge value 1
    for joining current display names to traffic series; renames therefore keep
    history keyed by `client_id`.
- Token is passed via environment / secret, never logged.

### 3. Prometheus

- Official Prometheus image (pinned version), config in
  `monitoring/prometheus/prometheus.yml` mounted read-only.
- Scrape `exporter:9101` every 5s.
- Retention: `--storage.tsdb.retention.time=400d` (current + 13 months), stored
  in a named volume (`prometheus_data`). Configurable via compose.
- No host port published and only on the internal `monitoring` network.
- No alerting rules required.

### 4. Grafana

- Official Grafana image (pinned version), provisioning files and dashboard JSON
  in `monitoring/grafana/` mounted read-only:
  - provisioned Prometheus datasource `http://prometheus:9090`;
  - provisioned dashboard(s) loaded from the repo.
- Admin credentials from `.env` (`GRAFANA_ADMIN_USER`,
  `GRAFANA_ADMIN_PASSWORD`); login required. Data in named volume
  (`grafana_data`).
- Networks: `monitoring` (to reach Prometheus) and `proxy` (so the existing
  nginx-proxy-manager can expose it like wg-easy on port 3000). No direct host
  port publish.
- Dashboard content:
  - **Live per-client bandwidth:** current upload and download rates per client
    (wire bytes, with original/inner also available; refresh ~5s, rate window
    ~30–60s). Separate upload and download series, plus totals.
  - **Monthly totals:** table per client with upload and download volumes in
    human-readable bytes for the selected month, defaulting to the current
    calendar month (`now/M` → `now`); changing the Grafana time range to a past
    month shows that month. Sums tiers by `client_id`; joins
    `llg_client_info` for current name/IP; includes wire totals, original
    totals, and FEC overhead (`wire - original`). Includes direct-path clients.
  - **FEC overhead:** per-client wire vs original volume or overhead amount/
    percentage.
- Dashboard is explicitly labeled upload (client → server) and download
  (server → client).

### 5. Networking, config, and secrets

- New internal network `monitoring` for Prometheus ↔ exporter and
  exporting/Prometheus↔Grafana. Exporter also joins `proxy` to reach
  `wg-easy:51821`; Grafana also joins `proxy` for nginx-proxy-manager access.
- `.env` (already gitignored) holds `WG_EASY_METRICS_TOKEN`,
  `GRAFANA_ADMIN_USER`, `GRAFANA_ADMIN_PASSWORD`; add a tracked `.env.example`
  with placeholders.
- Operator setup documented in README:
  1. In wg-easy Admin Panel → General → Metrics: enable JSON metrics and set a
     Bearer Password matching `WG_EASY_METRICS_TOKEN` (Prometheus endpoint need
     not be enabled).
  2. Configure `.env`.
  3. `podman compose up -d --build`.
  4. Add an nginx-proxy-manager proxy host for `grafana:3000` (HTTPS), similar
     to the wg-easy admin UI.
- No changes to `vps-start.sh` behaviour beyond picking up the compose file.

## Verification

- Build the patched UDPspeeder image; confirm all 8 speederv2 processes still
  start and stats files appear and update atomically.
- Exporter tests with fixture stats + wg-easy JSON: socket-endpoint-to-client
  attribution, upload/download direction mapping, wire vs original mapping,
  direct-path fallback (wire == original, zero overhead), counter
  reset/reconnect accumulation, unmatched connection skipped.
- `podman compose config` validates the stack; bring up the stack and confirm
  Prometheus targets are up and Grafana dashboard queries return live and
  monthly data.
- Functional check with a real client generating traffic: compare dashboard
  upload/download rates against `wg show`/udpspeeder stats and confirm
  upload/download are not swapped and wire >= original.

## Open items / left to the builder

- Exact Go package layout, CLI flag name/format, JSON schema, Prometheus metric
  names, and patch placement.
- Pinned Prometheus/Grafana/image versions and exact resource limits.
- Exact PromQL and Grafana dashboard panel layout.
- UUID/uid handling for the shared stats volume between `udpspeeder` (runs as
  non-root `udpspeeder`) and the exporter.
- If LLG ever sends multiple WireGuard peers through one outer UDPspeeder
  connection, per-conv stats splitting would be needed; current assumption is
  one peer per connection.
- Best-effort accounting is a deliberate decision for now; durable exporter
  state and flush-on-close are explicitly out of scope and can be added later
  if exact totals become necessary.
