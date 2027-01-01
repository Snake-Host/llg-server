# LLG Server

Self-hostable VPS stack for [LossLessGaming (LLG)](https://github.com/Snake-Host/llg): **wg-easy** (WireGuard + management UI), **UDPspeeder**, and a per-client monitoring stack (**exporter**, **Prometheus**, **Grafana**) in one Podman/Docker Compose project.

The client connects its UDPspeeder tiers to this server on UDP ports `33820`–`33827` and uses host UDP `33819` for direct WireGuard tunnels.

## Layout (on the VPS: `/opt/LossLessGaming`)

- `docker-compose.yml` — single compose file (`name: LossLessGaming`) with the core and monitoring services:
  - **wg-easy** — publishes UDP `33819:33819/udp` on the host for direct WireGuard tunnels, listens on the internal `losslessgaming_wg` network (`10.42.42.42:33819`), and uses the external `proxy` network for its admin UI. Set `ListenPort = 33819` in its persistent `wg0.conf`.
  - **udpspeeder** — publishes UDP `33820`–`33827` and forwards internally to `10.42.42.42:33819`. It writes per-connection stats snapshots to the `./monitoring/data/udpspeeder-stats` bind mount. Each `speederv2` instance runs with `--disable-obscure --disable-checksum`; `--disable-checksum` must match the LLG client (which also passes it) to save CPU/bandwidth, while WireGuard still authenticates the tunneled traffic.
    - Tiers in the single container (tmux session `udpspeeder`, windows T0–T7; the LLG client selects the same UDP ports as S0–S7):
      - T0 `33820` `1:0`
      - T1 `33821` `1:1`
      - T2 `33822` `1:5`
      - T3 `33823` `1:10`
      - T4 `33824` `1:20`
      - T5 `33825` `1:50`
      - T6 `33826` `1:100`
      - T7 `33827` `1:200`
  - **exporter** (`llg-exporter`) — reads UDPspeeder stats from `./monitoring/data/udpspeeder-stats` (read-only) and wg-easy's metrics, then exposes Prometheus metrics internally on `:9101`.
  - **node-exporter** (`llg-node-exporter`) — runs in the host network namespace so host network counters are real, but binds only to the internal monitoring gateway `10.89.2.1:9100` (not published publicly).
  - **cadvisor** (`llg-cadvisor`) — cAdvisor instance for essential 1s per-container CPU/memory/network metrics via the rootful Podman socket; disk/filesystem and other expensive metric groups are disabled for CPU. Internal-only on the `monitoring` network.
  - **prometheus** — scrapes `llg-exporter`, essential host metrics (CPU, RAM, NET, load), and essential container metrics every 1s; selected remaining host metrics (filesystem) every 60s. Stores history in `./monitoring/data/prometheus` with **35-day retention**.
  - **grafana** — serves the provisioned dashboards (`LLG Client Usage`, `LLG Client Monthly`, `LLG Host`, `LLG Containers`) on `:3000` over the `monitoring` and `proxy` networks, with data in `./monitoring/data/grafana`.
- Persistent monitoring data uses local bind mounts under `monitoring/data/` (gitignored): `udpspeeder-stats` (shared UDPspeeder stats snapshots), `prometheus` (Prometheus time-series data), and `grafana` (Grafana state). Run `sudo ./monitoring/prepare-data-dirs.sh` once (or use `vps-start.sh` as root) to create them with the ownership each container expects.
- `udpspeeder/` — Dockerfile, container entrypoint, tmux config, stats patch, and the UDPspeeder source tarball.
- `monitoring/exporter/` — Go exporter source and Dockerfile; joins wg-easy client identity with UDPspeeder counters and exposes Prometheus metrics.
- `monitoring/prometheus/` — Prometheus configuration (`prometheus.yml`).
- `monitoring/grafana/` — Grafana provisioning (datasource and dashboard provider) and the `llg-client-usage`, `llg-host`, and `llg-containers` dashboard JSON files.
- `wg-easy/etc_wireguard/` — persistent WireGuard config/database (`wg0.conf`, `wg-easy.db`; generated on the VPS, contains private keys — keep secret and never commit).
- `wg-easy/entrypoint.sh` — container entrypoint wrapper that prefers the proxy/admin network route for VPN egress regardless of interface ordering.
- `.env.example` — tracked template for monitoring secrets; copy to gitignored `.env` and fill in on the VPS.
- `vps-start.sh` — VPS startup helper (run as root; set `LLG_USER` to grant a non-root user ACL access to the Podman socket and WireGuard config directory).

## Network / NAT notes

- `wg-easy` runs kernel WireGuard and mounts `losslessgaming_wg` at static `10.42.42.42` plus the external `proxy` network for the admin UI. Its kernel `wg0` MTU is set to **1400** (instead of 1420) to leave room for UDPspeeder encapsulation over a 1492-byte path.
- The `wg-easy` database hooks apply MASQUERADE on all outbound interfaces except `wg0` (`! -o wg0`), and `entrypoint.sh` prefers the proxy-network default route. This avoids depending on container interface naming or route ordering.
- `proxy` is an external Podman network created by the separate `/opt/admin` stack (nginx-proxy-manager). Start `/opt/admin/docker-compose.yml` first or ensure `proxy` exists.
- Keep your own backups of server WireGuard state; never store backups in this repository.

## Recreating on a VPS

1. Install Podman and its Compose provider.
2. Ensure the external `proxy` network exists (start `/opt/admin/docker-compose.yml`).
3. Clone this repository to `/opt/LossLessGaming` and place your own persistent WireGuard state in `wg-easy/etc_wireguard/` (never commit it):
   ```bash
   git clone https://github.com/Snake-Host/llg-server.git /opt/LossLessGaming
   ```
4. Copy or run the startup helper (for example `cp vps-start.sh /opt/vps-start.sh`), then prepare the bind-mount data directories and run Compose:
   ```bash
   sudo /opt/LossLessGaming/monitoring/prepare-data-dirs.sh
   podman compose -f /opt/LossLessGaming/docker-compose.yml up -d --build
   ```
5. Verify:
   ```bash
   podman ps
   podman exec wg-easy wg show
   podman exec udpspeeder tmux list-windows -t udpspeeder
   podman top udpspeeder -eo pid,args
   ```
   `wg-easy` should publish `0.0.0.0:33819->33819/udp` (admin UI exposed only on internal networks); `udpspeeder` should publish `0.0.0.0:33820-33827->33820-33827/udp`.

Attach to the in-container tmux session with:

```bash
podman exec -it udpspeeder tmux attach -t udpspeeder
```

The prefix inside that session is `Ctrl-a`; detach with `Ctrl-a d`.

## Connecting clients

Create a WireGuard client config from wg-easy, save the standard client config as `wireguard.conf`, and import it in the LLG client. The client endpoint must match your VPS address and port. Client UDPspeeder tiers connect to your VPS address (for example `203.0.113.10`) on ports `33820` (S0) and `33821`–`33827` (S1–S7). Both client and server `speederv2` use `--disable-checksum`, so update the VPS stack together with the LLG client. Direct WireGuard tunnels use host UDP `33819`; wg-easy and udpspeeder talk internally over `10.42.42.42:33819`.

## Monitoring

The stack includes provisioned Grafana dashboards in the **LLG** folder:
- **LLG Client Usage** — live per-client upload/download bandwidth (in bits/s) on a 1s refresh, last 5 minutes only (kept lightweight).
- **LLG Client Monthly** — current-month per-client wire/original totals and UDPspeeder FEC overhead, with a slower 1-minute refresh.
- **LLG Host** — host CPU, RAM, load, network throughput, and slow-resolution filesystem usage.
- **LLG Containers** — per-container CPU, memory, and network throughput.

Host and container essential metrics (CPU, RAM, NET, load) are scraped every **1s**; selected remaining host metrics (filesystem) are scraped every **60s**. Unused `node_exporter` collectors and cAdvisor disk/filesystem/non-essential metric groups are disabled to reduce CPU use. Prometheus retains **35 days** of history: current-month per-client totals remain available, but older months are not retained.

Resource notes on the current 1-vCPU / 1 GB VPS after CPU trimming: Prometheus ~50–80 MB, Grafana ~120–150 MB, cAdvisor ~40 MB, node_exporter ~7 MB, leaving ~250–280 MB available memory. Expect roughly 0.5–1 GB of Prometheus disk for 35 days of 1s/60s metrics (17 GB free). Watch memory headroom if adding more containers or Grafana load.

1. **Enable wg-easy metrics.** In the wg-easy Admin Panel, go to **General → Metrics**, enable **JSON metrics**, and set the **Bearer Password** to the same value as `WG_EASY_METRICS_TOKEN` in `.env`. (Prometheus text-format metrics are not needed.)
2. **Configure secrets.** Copy the tracked template and set the token and Grafana admin credentials:
   ```bash
   cp .env.example .env
   ```
   Set `WG_EASY_METRICS_TOKEN` (matching the wg-easy Bearer Password), `GRAFANA_ADMIN_USER`, and `GRAFANA_ADMIN_PASSWORD` in `.env`. `.env` is gitignored; never commit real secrets.
3. **Prepare data directories and start the stack.** Run the permissions helper once as root so the non-root containers can write their bind mounts, then start Compose:
   ```bash
   sudo ./monitoring/prepare-data-dirs.sh
   podman compose up -d --build
   ```
   `vps-start.sh` also runs the helper automatically when started as root.
4. **Expose Grafana.** In nginx-proxy-manager, add a proxy host for `grafana:3000` over HTTPS, using the same approach as the wg-easy admin UI. Log in with the Grafana admin credentials from `.env`; the **LLG Client Usage**, **LLG Client Monthly**, **LLG Host**, and **LLG Containers** dashboards are provisioned under the **LLG** folder.
5. **Metrics meaning.**
   - **Upload** is client → server; **download** is server → client.
   - `wire` includes FEC parity/overhead; `original` is the inner traffic. Overhead is `wire - original`. Do not add `wire` and `original` together.
   - Direct-WireGuard clients have `wire == original` (zero FEC overhead).
   - Counters measure UDP payload bytes only, not outer IP/UDP headers.
6. **Monthly totals.** The dashboard defaults to the current calendar month; Prometheus retains 35 days, so current-month totals work but historical months older than 35 days are not available.
7. **Best-effort accounting.** Exporter state is in-memory only. Small gaps are possible during an exporter or UDPspeeder outage or restart, and totals are not durable across outages.
8. **Security.** Prometheus, the exporter, `node_exporter`, and `cAdvisor` are internal-only and publish no host ports. Grafana requires login and is reachable only through the `proxy` network (nginx-proxy-manager).
9. **Post-deploy check.**
   - Open Prometheus internally (for example `podman exec llg-prometheus wget -qO- 'http://localhost:9090/api/v1/targets'`) and confirm `llg-exporter`, `node-exporter-fast`, `node-exporter-slow`, and `cadvisor-fast` are **up**.
   - Confirm the **LLG Host** and **LLG Containers** dashboards are populated, and **LLG Client Usage** still refreshes every 1s with bits/s live graphs.
   - Check `free -m` and `podman stats --no-stream` after startup to confirm memory remains healthy on the VPS.

## License

Original LLG server configuration/scripts are dual-licensed under the GNU AGPL-3.0-or-later or a commercial license; see `LICENSE` and `LICENSE-COMMERCIAL.md`. UDPspeeder remains under its own MIT license (`licenses/UDPspeeder-MIT.md`); wg-easy and container base images are distributed under their respective upstream licenses.
