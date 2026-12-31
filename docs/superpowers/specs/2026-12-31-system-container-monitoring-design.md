# Host and Container Monitoring Expansion — Design

Date: 2026-12-31

## Intent

Expand the existing Prometheus/Grafana monitoring stack to cover the whole VPS
host and its containers, while keeping the existing per-WireGuard-client
monitoring behavior intact:

- Host metrics via `node_exporter`.
- Container metrics via `cAdvisor` (Podman rootful on the VPS).
- CPU, RAM, network, and host load at **1s** scrape resolution.
- Other host/container metrics at a slower **60s** scrape resolution.
- Prometheus retention: **35 days** (at least 30 days; covers any full calendar
  month).
- The existing **LLG Client Usage** dashboard keeps its 1s refresh, 1s exporter
  scrape, bits/s live graphs, and per-client FEC semantics.

## Goals

- Add `node_exporter` and `cAdvisor` as internal-only containers on the
  `monitoring` network, pinned images, no host ports.
- Scrape essential host/container metrics every 1s and all remaining metrics
  every 60s using separate Prometheus jobs with metric relabeling.
- Add provisioned Grafana dashboards for **Host** and **Containers** in the
  existing **LLG** folder.
- Reduce Prometheus retention to 35 days and document the consequence: current
  month per-client totals remain available; older months do not.
- Measure/verify memory and disk impact on the 1-vCPU / 1 GB VPS.

## Non-goals

- Alerting, logs, traces, NetFlow, or per-process profiling.
- Adding a second Prometheus/VictoriaMetrics instance.
- Changing the existing per-client exporter, its metrics, or LLG dashboard
  panels/units/refresh.

## Anti-goals

- Scraping all host/container metrics at 1s for 35 days (would blow storage/RAM
  on this VPS).
- Exposing node_exporter/cAdvisor/Grafana beyond the internal networks or
  publishing host ports.
- Breaking wg-easy/udpspeeder, overwriting the VPS's existing `MTU=1480`
  udpspeeder setting, or touching WireGuard state.

## Constraints and findings

- VPS: 1 vCPU, 967 MB RAM (~295 MB available before this work), 17 GB disk free.
  Grafana uses ~227 MB, Prometheus ~50 MB. Memory is tight; filter metrics and
  verify after deployment.
- Prometheus cannot set scrape intervals per metric. Two scrape jobs against
  the same exporter endpoint, with `metric_relabel_configs` keep/drop rules,
  gives 1s for essential metrics and 60s for the rest without duplicating
  stored series.
- The 1s jobs still fetch the full `/metrics` response and drop non-essential
  series via relabeling; cAdvisor needs `--housekeeping_interval=1s` (and
  predictable housekeeping) for values to change at 1s.
- Pinned images: `docker.io/prom/node-exporter:v1.13.1` and
  `ghcr.io/google/cadvisor:v0.62.0` (cAdvisor v0.62.0 tags verified on GHCR).
- cAdvisor runs against rootful Podman's socket `/run/podman/podman.sock`
  (`--podman=unix:///run/podman/podman.sock`) and needs host mounts for
  rootfs/sys/cgroup/container storage/socket.
- Existing compose uses local bind mounts under `monitoring/data/` and the
  `monitoring` bridge network; new services join `monitoring` only.
- Deployment target `madrid.zerith.cloud` has the stack at `/opt/LossLessGaming`
  with `.env`, wg-easy state, and monitoring bind-mount data that must be
  preserved.

## Approaches considered

1. **Two Prometheus instances** (existing 400d client instance + new 7d/35d
   system instance): preserves long client history but costs another ~50 MB+
   RAM and extra configuration on a 1 GB VPS. Rejected.
2. **Run duplicate exporters** (fast-only and slow-only node_exporter/cAdvisor):
   clean metric split but doubles exporter memory/processes. Rejected,
   especially for cAdvisor.
3. **Chosen: single Prometheus, 35-day retention, 1s and 60s scrape jobs per
   exporter with metric relabeling.**

## Design

### Prometheus scrape jobs

Keep `llg-exporter` unchanged at `scrape_interval: 1s`,
`scrape_timeout: 800ms`. Add:

- `node-exporter-fast` — target `node-exporter:9100`, 1s interval/800ms timeout,
  keep only essential host metrics.
- `node-exporter-slow` — same target, 60s interval/10s timeout, drop the
  essential host metrics so the rest are stored at 60s.
- `cadvisor-fast` — target `cadvisor:8080`, 1s interval/800ms timeout, keep
  only essential container metrics.
- `cadvisor-slow` — same target, 60s interval/10s timeout, drop the essential
  container metrics.

Essential host metrics (`node_exporter`):
- CPU (`node_cpu_seconds_total`), memory (total/available/cached/buffers/
  swap total+free), load (`node_load1/5/15`), network (rx/tx bytes, packets,
  errors, drops on physical interfaces; exclude `veth*`/`podman*`/`lo` noise
  via relabeling).
- Everything else exposed by node_exporter (filesystem, diskstats, other
  collectors) at 60s.

Essential container metrics (`cAdvisor`):
- Per-container CPU (`container_cpu_usage_seconds_total`), memory
  (`container_memory_working_set_bytes`, `container_memory_usage_bytes`,
  `container_spec_memory_limit_bytes`), network (rx/tx bytes/packets/errors/
  drops).
- Everything else exposed by cAdvisor at 60s.

Prometheus command changes retention from 400d to `35d`.

### Containers

- `node-exporter`: `docker.io/prom/node-exporter:v1.13.1`, internal only,
  mounted host `/proc`, `/sys`, `/` read-only with `--path.rootfs=/host`,
  `--path.procfs=/host/proc`, `--path.sysfs=/host/sys`.
- `cAdvisor`: `ghcr.io/google/cadvisor:v0.62.0`, internal only, host mounts
  for `/:/rootfs:ro`, `/sys:/sys:ro`, `/var/lib/containers:/var/lib/containers:ro`,
  `/run/podman:/run/podman:ro` (or equivalent verified mounts), flags
  `--housekeeping_interval=1s`, `--allow_dynamic_housekeeping=false`,
  `--podman=unix:///run/podman/podman.sock`.
- Both restart unless-stopped and join only the `monitoring` network.
- Implementation amendment after live verification: `node-exporter` runs in the
  host network namespace (host `netdev` counters require it) but listens only on
  the fixed `monitoring` bridge gateway `10.89.2.1:9100`; Prometheus targets
  that address. `cAdvisor` uses a single lightweight `cadvisor` instance
  (`cpu,memory,network`, 1s housekeeping) with disk/filesystem and expensive
  non-essential metric groups disabled; this keeps 1s scrapes reliable and
  avoids filesystem-scan stalls. `node_exporter` runs only the collectors used
  by the dashboards; monthly Grafana tables moved to a separate 1-minute-refresh
  dashboard (`LLG Client Monthly`).

### Grafana dashboards

Provision two new dashboards in `monitoring/grafana/dashboards/` (LLG folder):

- `llg-host.json` — host CPU usage, RAM/swap, load average, network throughput
  in bits/s, plus slow-resolution disk/filesystem panels. Live panels use a 5m
  override and rate windows around 10s; dashboard refreshes every 1s.
- `llg-containers.json` — per-container CPU, memory working set/usage/limit,
  network throughput in bits/s, and slow-resolution container metrics. Live
  panels use 1s refresh and 5m override.

Existing `llg-client-usage.json` and datasource remain functionally unchanged.

### Documentation and deployment

Update README with new services, dashboards, metric tiers, 35-day retention
(and older monthly-history loss), and memory/disk notes. Deploy to
`madrid.zerith.cloud` preserving `.env`, wg-easy state, existing monitoring
data, and remote udpspeeder `MTU=1480`; verify target health, sample intervals
(1s fast / 60s slow), container name discovery, LLG dashboard still updating
1s in bits/s, and memory/disk use.

## What's left to the builder

- Exact PromQL/dashboard panel layouts and legend formatting.
- Exact cAdvisor host mount combination and flags needed on this Podman
  version (verify container names/metrics appear).
- Exact relabel regexes and any additional noise filtering needed to keep
  series count/memory in budget.
- Prometheus/Podman deployment steps and post-deploy measurements.
