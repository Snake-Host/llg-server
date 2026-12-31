# Host and Container Monitoring Expansion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add 1s essential-metric and 60s full-metric host/container monitoring via `node_exporter` and `cAdvisor`, with 35-day Prometheus retention, while preserving the existing per-client LLG dashboard behavior.

**Architecture:** `node_exporter` and `cAdvisor` run internal-only on the `monitoring` network. Prometheus scrapes each with two jobs: a 1s job keeping essential CPU/RAM/NET/load series via `metric_relabel_configs`, and a 60s job keeping the remaining series. Retention drops from 400d to 35d. Two provisioned Grafana dashboards are added in the LLG folder; the existing client dashboard is untouched.

**Tech Stack:** Prometheus v3.17.0, Grafana 13.4.1, `node_exporter` v1.13.1, `cAdvisor` v0.62.0, Podman/Compose, bind-mounted data.

**Spec:** `docs/superpowers/specs/2026-12-31-system-container-monitoring-design.md`

## Global Constraints

- Host/container essential metrics (CPU, RAM, NET, load) scrape at **1s**; all other host/container metrics at **60s**.
- Prometheus retention is **35 days** (`--storage.tsdb.retention.time=35d`), replacing 400d.
- Keep `llg-exporter` scrape at **1s**, LLG dashboard refresh at **1s**, live graphs in **bits/s**, and all per-client FEC/wire/original semantics and panels unchanged.
- Pin images: `docker.io/prom/node-exporter:v1.13.1`, `ghcr.io/google/cadvisor:v0.62.0`, `docker.io/prom/prometheus:v3.17.0`, `docker.io/grafana/grafana:13.4.1`.
- New services join only the `monitoring` network; no host ports; restart unless-stopped.
- cAdvisor uses rootful Podman socket `unix:///run/podman/podman.sock`, `--housekeeping_interval=1s`, `--allow_dynamic_housekeeping=false`.
- Preserve bind mounts under `monitoring/data/`, `.env`, wg-easy state, and the VPS's remote `MTU=1480` `udpspeeder/container-start.sh` setting.
- Never commit `.env` or runtime data; keep dashboards/files in repo and provisioned via mounts.

## Review Focus

- cAdvisor on rootful Podman fails to discover containers or exposes opaque IDs instead of names; dashboard panels must show named LLG containers. (Verified in Task 5 against live cAdvisor metrics.)
- Fast/slow jobs both store the same metric, causing duplicate series or double counting; each metric name must belong to exactly one job. (Verified in Task 1 regex checks and Task 5 job/label checks.)
- 1s scraping of host/container exporters pushes the 1GB VPS into memory/CPU pressure or OOM; stack and LLG dashboard must stay responsive. (Verified in Task 5 memory/health checks.)
- Prometheus retention/config change disrupts LLG dashboard live behavior or current-month totals. (Verified in Task 5 browser/API checks.)
- Host network metrics include Podman veth/podman interface noise; essential NET panels should show physical interfaces only while slow job may retain other metrics. (Verified in Task 1 relabel rule and Task 5 sample checks.)

---

### Task 1: Add node_exporter/cAdvisor services and Prometheus fast/slow jobs

**Files:**
- Modify: `docker-compose.yml`
- Modify: `monitoring/prometheus/prometheus.yml`

**Interfaces:**
- Compose services:
  - `node-exporter`: image `docker.io/prom/node-exporter:v1.13.1`, container `llg-node-exporter`, restart unless-stopped, command `--path.rootfs=/host`, `--path.procfs=/host/proc`, `--path.sysfs=/host/sys`; volumes `/proc:/host/proc:ro`, `/sys:/host/sys:ro`, `/:/host:ro,rslave`; networks `[monitoring]`; no ports.
  - `cadvisor`: image `ghcr.io/google/cadvisor:v0.62.0`, container `llg-cadvisor`, restart unless-stopped, command `--housekeeping_interval=1s`, `--allow_dynamic_housekeeping=false`, `--podman=unix:///run/podman/podman.sock`; volumes `/:/rootfs:ro`, `/sys:/sys:ro`, `/var/lib/containers:/var/lib/containers:ro`, `/run/podman:/run/podman:ro`; networks `[monitoring]`; no ports.
- Prometheus service command changes `--storage.tsdb.retention.time=400d` → `--storage.tsdb.retention.time=35d`.
- `prometheus.yml`:
  - global `scrape_interval: 60s`, `scrape_timeout: 10s`.
  - keep `llg-exporter` job at `scrape_interval: 1s`, `scrape_timeout: 800ms`.
  - add `node-exporter-fast` (target `node-exporter:9100`, 1s/800ms, `metric_relabel_configs` keep regex `node_cpu_seconds_total|node_memory_MemAvailable_bytes|node_memory_MemTotal_bytes|node_memory_Cached_bytes|node_memory_Buffers_bytes|node_memory_SwapTotal_bytes|node_memory_SwapFree_bytes|node_load1|node_load5|node_load15|node_network_(receive|transmit)_(bytes|packets|errs|drop)_total`, then drop matching `source_labels: [__name__, device]` regex `node_network_(receive|transmit)_(bytes|packets|errs|drop)_total;(lo|veth.*|podman.*|br-.*)`).
  - add `node-exporter-slow` (same target, 60s/10s, `metric_relabel_configs` drop the same essential metric-name regex so remaining metrics are stored at 60s only).
  - add `cadvisor-fast` (target `cadvisor:8080`, 1s/800ms, keep regex `container_cpu_usage_seconds_total|container_memory_working_set_bytes|container_memory_usage_bytes|container_spec_memory_limit_bytes|container_network_(receive|transmit)_(bytes|packets|errors|packets_dropped)_total`).
  - add `cadvisor-slow` (same target, 60s/10s, drop the same cAdvisor essential regex).

- [ ] **Step 1: Add compose services and update Prometheus config**

Implement the exact services and scrape jobs above. Keep all existing services/mounts/networks intact except the Prometheus command retention value.

- [ ] **Step 2: Validate configuration**

Run:
```bash
podman compose --env-file .env.example config >/tmp/opencode/system-monitoring-compose.yml
grep -q 'storage.tsdb.retention.time=35d' /tmp/opencode/system-monitoring-compose.yml
grep -q 'llg-node-exporter' /tmp/opencode/system-monitoring-compose.yml
grep -q 'llg-cadvisor' /tmp/opencode/system-monitoring-compose.yml
podman run --rm -v "$PWD/monitoring/prometheus/prometheus.yml:/etc/prometheus/prometheus.yml:ro" --entrypoint /bin/promtool docker.io/prom/prometheus:v3.17.0 check config /etc/prometheus/prometheus.yml
```
Expected: compose config exits 0; all greps match; promtool prints `SUCCESS`.

- [ ] **Step 3: Verify fast/slow metric regexes are disjoint and cover expected names**

Run:
```bash
python3 - <<'PY'
import yaml
c = yaml.safe_load(open('monitoring/prometheus/prometheus.yml'))
jobs = {j['job_name']: j for j in c['scrape_configs']}
for fast, slow in [('node-exporter-fast','node-exporter-slow'), ('cadvisor-fast','cadvisor-slow')]:
    fast_keep = [r for r in jobs[fast]['metric_relabel_configs'] if r.get('action') == 'keep'][0]['regex']
    slow_drop = [r for r in jobs[slow]['metric_relabel_configs'] if r.get('action') == 'drop'][0]['regex']
    assert fast_keep == slow_drop, (fast, slow)
    assert jobs[fast]['scrape_interval'] == '1s'
    assert jobs[slow]['scrape_interval'] == '60s'
print('fast/slow regexes match and intervals are 1s/60s')
PY
```
Expected: prints `fast/slow regexes match and intervals are 1s/60s`.

- [ ] **Step 4: Commit**

```bash
git add docker-compose.yml monitoring/prometheus/prometheus.yml
git commit -m "feat(monitoring): add node exporter and cadvisor scrape tiers"
```

---

### Task 2: Add LLG Host Grafana dashboard

**Files:**
- Create: `monitoring/grafana/dashboards/llg-host.json`

**Interfaces:**
- Dashboard UID `llg-host`, title `LLG Host`, timezone `browser`, refresh `1s`, default time `now-1h` to `now`, `timepicker.refresh_intervals` includes `"1s"`, datasource uid `prometheus`.
- Panels (all `timeseries` unless noted; live panels `timeFrom: "5m"`, `interval: "1s"`):
  1. `Host CPU usage` — unit `percentunit`: `(1 - avg(rate(node_cpu_seconds_total{mode="idle"}[10s]))) * 100`.
  2. `Host memory` — unit `bytes`, targets:
     - `label_replace(node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes, "kind", "used", "instance", ".*")`
     - `label_replace(node_memory_MemAvailable_bytes, "kind", "available", "instance", ".*")`
     with legend `{{kind}}`.
  3. `Host swap` — unit `bytes`: `node_memory_SwapTotal_bytes - node_memory_SwapFree_bytes`.
  4. `Host load average` — unit `short`, targets `node_load1`, `node_load5`, `node_load15`, legends `1m`, `5m`, `15m`.
  5. `Host network throughput` — unit `bps`, two targets:
     - `sum(rate(node_network_receive_bytes_total{device!~"lo|veth.*|podman.*|br-.*"}[10s]) * 8)`, legend `rx`
     - `sum(rate(node_network_transmit_bytes_total{device!~"lo|veth.*|podman.*|br-.*"}[10s]) * 8)`, legend `tx`
  6. `Host filesystem usage` — `table`, unit `bytes`, slow-resolution (`timeFrom: "1h"`): `node_filesystem_size_bytes{mountpoint="/",fstype!~"overlay|tmpfs|proc"} - node_filesystem_avail_bytes{mountpoint="/",fstype!~"overlay|tmpfs|proc"}`.
- All panels include descriptions noting 1s or 60s resolution; layout non-overlapping 24-col grid.

- [ ] **Step 1: Write the provisioned dashboard JSON**

Create the file with the metadata and 6 panels above.

- [ ] **Step 2: Validate JSON and panel requirements**

Run:
```bash
jq -e '.uid == "llg-host" and .refresh == "1s" and (.panels | length) == 6' monitoring/grafana/dashboards/llg-host.json
jq -e '.timepicker.refresh_intervals | index("1s") != null' monitoring/grafana/dashboards/llg-host.json
jq -e '[.panels[] | select(.title != "Host filesystem usage") | .timeFrom] | all(. == "5m")' monitoring/grafana/dashboards/llg-host.json
jq -e '[.panels[] | select(.title == "Host network throughput") | .fieldConfig.defaults.unit] == ["bps"]' monitoring/grafana/dashboards/llg-host.json
```
Expected: all four commands exit 0.

- [ ] **Step 3: Commit**

```bash
git add monitoring/grafana/dashboards/llg-host.json
git commit -m "feat(grafana): add host monitoring dashboard"
```

---

### Task 3: Add LLG Containers Grafana dashboard

**Files:**
- Create: `monitoring/grafana/dashboards/llg-containers.json`

**Interfaces:**
- Dashboard UID `llg-containers`, title `LLG Containers`, timezone `browser`, refresh `1s`, default time `now-1h` to `now`, `timepicker.refresh_intervals` includes `"1s"`, datasource uid `prometheus`.
- Panels (all `timeseries` unless noted; live panels `timeFrom: "5m"`, `interval: "1s"`):
  1. `Container CPU usage` — unit `percentunit`: `sum by (name) (rate(container_cpu_usage_seconds_total{name!=""}[10s])) * 100`.
  2. `Container memory working set` — unit `bytes`: `sum by (name) (container_memory_working_set_bytes{name!=""})`.
  3. `Container memory limit` — unit `bytes`: `sum by (name) (container_spec_memory_limit_bytes{name!=""})`.
  4. `Container network throughput` — unit `bps`, two targets:
     - `sum by (name) (rate(container_network_receive_bytes_total{name!=""}[10s]) * 8)`, legend `{{name}} rx`
     - `sum by (name) (rate(container_network_transmit_bytes_total{name!=""}[10s]) * 8)`, legend `{{name}} tx`
  5. `Container filesystem usage` — `table`, unit `bytes`, slow-resolution (`timeFrom: "1h"`): `sum by (name) (container_fs_usage_bytes{name!=""})`.
- All panels include descriptions noting 1s or 60s resolution; layout non-overlapping 24-col grid.
- If live cAdvisor labels differ on Podman (Task 5 verification), adjust label/aggregation queries inside this file and re-verify `jq` checks; keep the same panel titles/units/behavior.

- [ ] **Step 1: Write the provisioned dashboard JSON**

Create the file with the metadata and 5 panels above.

- [ ] **Step 2: Validate JSON and panel requirements**

Run:
```bash
jq -e '.uid == "llg-containers" and .refresh == "1s" and (.panels | length) == 5' monitoring/grafana/dashboards/llg-containers.json
jq -e '.timepicker.refresh_intervals | index("1s") != null' monitoring/grafana/dashboards/llg-containers.json
jq -e '[.panels[] | select(.title != "Container filesystem usage") | .timeFrom] | all(. == "5m")' monitoring/grafana/dashboards/llg-containers.json
jq -e '[.panels[] | select(.title == "Container network throughput") | .fieldConfig.defaults.unit] == ["bps"]' monitoring/grafana/dashboards/llg-containers.json
```
Expected: all four commands exit 0.

- [ ] **Step 3: Commit**

```bash
git add monitoring/grafana/dashboards/llg-containers.json
git commit -m "feat(grafana): add container monitoring dashboard"
```

---

### Task 4: Document the expanded stack and run local validation

**Files:**
- Modify: `README.md`

**Interfaces:**
- Layout entries for `node-exporter` (`llg-node-exporter`), `cadvisor` (`llg-cadvisor`), and dashboards `LLG Host` / `LLG Containers`.
- Monitoring section updates:
  - Prometheus retains **35 days**; current-month per-client totals remain, older months are not available.
  - Host/container essential metrics (CPU, RAM, NET, load) scrape at **1s**; remaining host/container metrics at **60s**.
  - New services internal-only, no host ports.
  - Dashboards in **LLG** folder; existing **LLG Client Usage** behavior/1s/bits unchanged.
  - Post-deploy check: Prometheus has 5 targets up, host/container dashboards populated, memory/disk usage checked.

- [ ] **Step 1: Update README**

Write the documentation updates above.

- [ ] **Step 2: Run full local validation**

Run:
```bash
cd /home/snake/Projects/llg-server
podman compose --env-file .env.example config >/dev/null
podman run --rm -v "$PWD/monitoring/prometheus/prometheus.yml:/etc/prometheus/prometheus.yml:ro" --entrypoint /bin/promtool docker.io/prom/prometheus:v3.17.0 check config /etc/prometheus/prometheus.yml
jq -e '.uid == "llg-host" and (.panels | length) == 6' monitoring/grafana/dashboards/llg-host.json >/dev/null
jq -e '.uid == "llg-containers" and (.panels | length) == 5' monitoring/grafana/dashboards/llg-containers.json >/dev/null
jq -e '.uid == "llg-client-usage" and (.panels | length) == 8 and .refresh == "1s"' monitoring/grafana/dashboards/llg-client-usage.json >/dev/null
cd monitoring/exporter && go test ./...
git diff --check
```
Expected: all commands pass; promtool prints `SUCCESS`; Go tests PASS.

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs: document host and container monitoring"
```

---

### Task 5: Deploy and verify on madrid.zerith.cloud

**Files:** remote `/opt/LossLessGaming/` only; no repo files changed except fixes discovered during verification (if any, commit them in this branch).

**Interfaces:**
- Back up remote compose/prometheus/grafana config before syncing.
- Sync `docker-compose.yml`, `README.md`, `monitoring/prometheus/`, `monitoring/grafana/dashboards/` to remote; do not touch `.env`, `wg-easy/etc_wireguard/`, `monitoring/data/`, or remote `udpspeeder/container-start.sh`.
- Run `podman compose up -d` via rootful `CONTAINER_HOST=unix:///run/podman/podman.sock`.

- [ ] **Step 1: Backup and sync to remote**

Run remote backup and rsync from the repo:
```bash
ssh madrid.zerith.cloud 'cd /opt/LossLessGaming && tar czf backup-pre-system-monitoring-20261231.tar.gz docker-compose.yml monitoring/prometheus monitoring/grafana/dashboards'
rsync -a docker-compose.yml README.md madrid.zerith.cloud:/opt/LossLessGaming/
rsync -a monitoring/prometheus/ madrid.zerith.cloud:/opt/LossLessGaming/monitoring/prometheus/
rsync -a monitoring/grafana/dashboards/ madrid.zerith.cloud:/opt/LossLessGaming/monitoring/grafana/dashboards/
```
Expected: backup file exists; sync exits 0.

- [ ] **Step 2: Deploy stack**

Run:
```bash
ssh madrid.zerith.cloud 'set -e; export CONTAINER_HOST=unix:///run/podman/podman.sock; cd /opt/LossLessGaming; podman compose up -d; sleep 10; podman ps --format "table {{.Names}}\t{{.Status}}"'
```
Expected: existing containers plus `llg-node-exporter` and `llg-cadvisor` are up; wg-easy/udpspeeder untouched; Prometheus recreated with 35d retention; Grafana running.

- [ ] **Step 3: Verify targets, scrape intervals, and metric discovery**

Run via remote podman:
- Prometheus `/api/v1/status/config` shows `retention.time=35d` (check container args or config; `podman inspect llg-prometheus` / process args).
- `/api/v1/targets?state=active` shows 5 jobs: `llg-exporter`, `node-exporter-fast`, `node-exporter-slow`, `cadvisor-fast`, `cadvisor-slow`, all `health="up"`, with 1s/60s intervals respecting tiers.
- Wait ~70s after startup, then query range for `node_load1` over 10s step 1s: ~10 samples spaced 1s; query range for a slow metric (e.g. `node_filesystem_size_bytes`) over 2m step 10s: samples spaced 60s.
- `curl` inside `monitoring` network or Prometheus API for `container_cpu_usage_seconds_total{name!=""}` returns LLG container names (e.g. `llg-grafana`, `udpspeeder`) not just IDs; `/metrics` from cadvisor has no errors; node_exporter host metrics present.
- New dashboards `LLG Host` and `LLG Containers` provisioned in LLG folder; existing `LLG Client Usage` still has refresh 1s, live panels bps/timeFrom 5m, and API queries return data.
- Check `free -m` and `podman stats --no-stream`; ensure memory remains healthy (no OOM/restarting containers); check Prometheus active series/storage estimate and disk free.

- [ ] **Step 4: Cleanup temporary/remote test artifacts and commit any fixes**

Remove any temporary test containers/files; preserve monitoring data and backup. If dashboard queries need label fixes discovered on live cAdvisor/node_exporter metrics, update repo files and commit them here, then sync and re-verify.

```bash
git status --short
```
Expected: working tree clean after any committed fixes; remote stack healthy.
