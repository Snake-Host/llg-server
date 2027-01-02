# LLG Server

Self-hostable VPS stack for [LossLessGaming (LLG)](https://github.com/Snake-Host/llg): **nginx-proxy-manager (npm)**, **wg-easy** (WireGuard + management UI), **UDPspeeder**, and a per-client monitoring stack (**exporter**, **Prometheus**, **Grafana**) in one Podman/Docker Compose project.

The client connects its UDPspeeder tiers to this server on UDP ports `33820`–`33827` and uses host UDP `51820` for direct WireGuard tunnels.

## Layout (on the VPS: `/opt/llg-server`)

- `docker-compose.yml` — single compose file (`name: LossLessGaming`) with the core and monitoring services:
  - **npm** — nginx-proxy-manager (`jc21/nginx-proxy-manager:2.17.1`) publishing HTTP `80`, HTTPS `443`, and the admin UI on `127.0.0.1:81`; persistent state lives in gitignored `./npm-data` and `./npm-letsencrypt`. It shares the compose-managed `wg` core network with `wg-easy` and `grafana`.
  - **wg-easy** — publishes UDP `51820:51820/udp` on the host for direct WireGuard tunnels, listens on the internal `losslessgaming_wg` core network (`10.42.42.42:51820`), which also carries its admin UI and VPN egress. Set `ListenPort = 51820` in its persistent `wg0.conf`.
  - **udpspeeder** — publishes UDP `33820`–`33827` and forwards internally to `10.42.42.42:51820`. It writes per-connection stats snapshots to the `./monitoring/data/udpspeeder-stats` bind mount. Each `speederv2` instance runs with `--disable-obscure --disable-checksum`; `--disable-checksum` must match the LLG client (which also passes it) to save CPU/bandwidth, while WireGuard still authenticates the tunneled traffic.
    - Tiers in the single container (tmux session `udpspeeder`, windows T0–T7; the LLG client selects the same UDP ports as S0–S7):
      - T0 `33820` `1:0`
      - T1 `33821` `1:1`
      - T2 `33822` `1:4`
      - T3 `33823` `1:9`
      - T4 `33824` `1:19`
      - T5 `33825` `1:49`
      - T6 `33826` `1:99`
      - T7 `33827` `1:199`
  - **iperf3** (`llg-iperf3`) — non-root, read-only `iperf 3.22.2` service sharing `wg-easy`'s single-homed network namespace, listening on TCP/UDP `5201`. It is reachable publicly via the published port (Direct) and through WireGuard at the server's WireGuard address (Via LLG). Open **TCP 5201 and UDP 5201 inbound** on the cloud provider's firewall for direct tests; no extra public port is needed for tunnel tests. Update `llg-server` and the LLG client together so the endpoint and benchmark feature match.
  - **limiter-udpspeeder** / **limiter-wireguard** (`llg-limiter-udpspeeder`, `llg-limiter-wireguard`) — tiny nftables sidecars sharing the `udpspeeder` and `wg-easy` network namespaces. They enforce **100 Mbps per outer client flow in each direction (upload and download separately)** on UDP `33820`–`33827`, UDP `51820`, and TCP/UDP `5201`. The limit counts outer IP packet bytes, including WireGuard, UDPspeeder FEC recovery packets, and UDP/IP headers, and applies per client endpoint (`IP:port`), so multiple clients behind one NAT remain distinct. Each sidecar has only `NET_ADMIN`, is read-only, publishes no ports, and keeps its rules in the kernel table `inet llg_limit`; idle meter entries expire after 5 minutes. This is not an aggregate cap across multiple simultaneous outer connections from one device, and it does not limit non-LLG services (npm/Grafana/SSH).
  - **exporter** (`llg-exporter`) — reads UDPspeeder stats from `./monitoring/data/udpspeeder-stats` (read-only) and wg-easy's metrics, then exposes Prometheus metrics internally on `:9101`.
  - **node-exporter** (`llg-node-exporter`) — runs in the host network namespace so host network counters are real, but binds only to the internal monitoring gateway `10.89.2.1:9100` (not published publicly).
  - **cadvisor** (`llg-cadvisor`) — cAdvisor instance for essential 1s per-container CPU/memory/network metrics via the rootful Podman socket; disk/filesystem and other expensive metric groups are disabled for CPU. Internal-only on the `monitoring` network.
  - **prometheus** — scrapes `llg-exporter`, essential host metrics (CPU, RAM, NET, load), and essential container metrics every 1s; selected remaining host metrics (filesystem) every 60s. Stores history in `./monitoring/data/prometheus` with **35-day retention**.
  - **grafana** — serves the provisioned dashboards (`LLG Client Usage`, `LLG Client Monthly`, `LLG Host`, `LLG Containers`) on `:3000` over the `monitoring` and `wg` core networks, with data in `./monitoring/data/grafana`.
- Persistent monitoring data uses local bind mounts under `monitoring/data/` (gitignored): `udpspeeder-stats` (shared UDPspeeder stats snapshots), `prometheus` (Prometheus time-series data), and `grafana` (Grafana state). Run `sudo ./monitoring/prepare-data-dirs.sh` once (or use `svc-start.sh` as root) to create them with the ownership each container expects.
- `udpspeeder/` — Dockerfile, container entrypoint, tmux config, stats patch, and the UDPspeeder source tarball.
- `monitoring/exporter/` — Go exporter source and Dockerfile; joins wg-easy client identity with UDPspeeder counters and exposes Prometheus metrics.
- `monitoring/prometheus/` — Prometheus configuration (`prometheus.yml`).
- `monitoring/grafana/` — Grafana provisioning (datasource and dashboard provider) and the `llg-client-usage`, `llg-client-monthly`, `llg-host`, and `llg-containers` dashboard JSON files.
- `wg-easy/etc_wireguard/` — persistent WireGuard config/database (`wg0.conf`, `wg-easy.db`; generated on the VPS, contains private keys — keep secret and never commit).
- `wg-easy/entrypoint.sh` — thin entrypoint wrapper around the upstream wg-easy process.
- `.env.example` — tracked template for monitoring secrets; the gitignored `.env` holds the real values on the VPS.
- `generate-env.sh` — creates `.env` if needed and generates any missing/empty/`change-me` value for `WG_EASY_METRICS_TOKEN`, `GRAFANA_ADMIN_USER` (default `admin`), and `GRAFANA_ADMIN_PASSWORD`; existing values are preserved. Writes `.env` with mode `0600`.
- `svc-start.sh` — VPS startup helper (run as root). Generates missing `.env` secrets, prepares binding data directories, grants `LLG_USER` (default `snake`, set empty to disable) ACL access to the Podman socket and `wg-easy/etc_wireguard/`, and starts the Compose stack.

## Network / NAT notes

- `wg-easy` is single-homed on the compose-managed `wg` core bridge (`losslessgaming_wg`, `10.42.42.0/24`) at static `10.42.42.42`. That network carries UDPspeeder forwarding, the admin UI, `npm`/`exporter`/`grafana` reachability, and VPN egress; `wg-easy` no longer joins a separate proxy network. Its kernel `wg0` MTU is set to **1400** (instead of 1420) to leave room for UDPspeeder encapsulation over a 1492-byte path, and `wg0` uses the separate `10.6.0.1/24` tunnel subnet so the bridge gateway `10.42.42.1` is not shadowed.
- The `wg-easy` database hooks apply MASQUERADE on all outbound interfaces except `wg0` (`! -o wg0`).
- The `monitoring` bridge (`10.89.2.0/24`) stays internal-only for Prometheus/cAdvisor/Grafana/exporter/node-exporter traffic. Access the npm admin UI through `127.0.0.1:81` (for example via an SSH tunnel).
- Keep your own backups of server WireGuard state, `.env`, `npm-data/`, and `npm-letsencrypt/`; never store backups in this repository.

## Per-client 100 Mbps cap (`llg-limiter-*`)

The two limiter sidecars install static nftables rules in their shared network namespaces:

- `llg-limiter-udpspeeder` meters outer UDPspeeder uploads (`dport 33820–33827`) and downloads (`sport 33820–33827`) per client endpoint.
- `llg-limiter-wireguard` meters outer direct-WireGuard UDP (`51820`) and benchmark TCP/UDP `5201`, per client endpoint.
- Both directions are capped independently at `12500000 bytes/second` (100 Mbps) of IP packet bytes, which includes FEC recovery packets and WireGuard/UDP/IP overhead.
- nftables' byte `limit` token bucket has a minimum bucket of one second of the configured rate (12.5 MB at 100 Mbps), so a short burst can exceed the nominal rate; sustained traffic is capped at 100 Mbps per direction. Benchmark clients additionally target 95% and stay below the sustained cap.
- Meter entries expire after 5 minutes of inactivity. Check loaded rules and counters with:
  ```bash
  podman exec llg-limiter-udpspeeder nft list table inet llg_limit
  podman exec llg-limiter-wireguard nft list table inet llg_limit
  ```

## Recreating on a VPS

1. Install Podman and its Compose provider.
2. Clone this repository to `/opt/llg-server` and place your own persistent WireGuard state in `wg-easy/etc_wireguard/` (never commit it):
   ```bash
   git clone https://github.com/Snake-Host/llg-server.git /opt/llg-server
   ```
3. Run the startup helper as root; it generates missing `.env` secrets, prepares the bind-mount data directories, sets ACLs, and runs Compose:
   ```bash
   sudo /opt/llg-server/svc-start.sh
   ```
   Or run the steps manually:
   ```bash
   /opt/llg-server/generate-env.sh
   sudo /opt/llg-server/monitoring/prepare-data-dirs.sh
   sudo podman compose -f /opt/llg-server/docker-compose.yml up -d --build
   ```
5. Verify:
   ```bash
   podman ps
   podman exec wg-easy wg show
   podman exec udpspeeder tmux list-windows -t udpspeeder
   podman top udpspeeder -eo pid,args
   ```
   `wg-easy` should publish `0.0.0.0:51820->51820/udp` (admin UI exposed only on internal networks); `udpspeeder` should publish `0.0.0.0:33820-33827->33820-33827/udp`.

Attach to the in-container tmux session with:

```bash
podman exec -it udpspeeder tmux attach -t udpspeeder
```

The prefix inside that session is `Ctrl-a`; detach with `Ctrl-a d`.

## Connecting clients

Create a WireGuard client config from wg-easy, save the standard client config as `wireguard.conf`, and import it in the LLG client. The client endpoint must match your VPS address and port. Client UDPspeeder tiers connect to your VPS address (for example `203.0.113.10`) on ports `33820` (S0) and `33821`–`33827` (S1–S7). Both client and server `speederv2` use `--disable-checksum`, so update the VPS stack together with the LLG client. Direct WireGuard tunnels use host UDP `51820`; wg-easy and udpspeeder talk internally over `10.42.42.42:51820`.

For the LLG **Benchmarks** tab, the `iperf3` endpoint is on TCP/UDP `5201`. Open TCP `5201` and UDP `5201` inbound on the VPS cloud firewall/security group (IPv4 at minimum; IPv6 too if dual-stack). Tunneled tests use the WireGuard path and the server's WireGuard address (`10.6.0.1:5201` in the deployed example), so they need no extra public port. The endpoint is unauthenticated; the per-client 100 Mbps limiter below and the `1G` iperf3 safety limit bound it.

## Monitoring

The stack includes provisioned Grafana dashboards in the **LLG** folder:
- **LLG Client Usage** — live per-client upload/download bandwidth (in bits/s) on a 1s refresh, last 5 minutes only (kept lightweight).
- **LLG Client Monthly** — current-month per-client wire/original totals and UDPspeeder FEC overhead, with a slower 1-minute refresh.
- **LLG Host** — host CPU, RAM, load, network throughput, and slow-resolution filesystem usage.
- **LLG Containers** — per-container CPU, memory, and network throughput.

Host and container essential metrics (CPU, RAM, NET, load) are scraped every **1s**; selected remaining host metrics (filesystem) are scraped every **60s**. Unused `node_exporter` collectors and cAdvisor disk/filesystem/non-essential metric groups are disabled to reduce CPU use. Prometheus retains **35 days** of history: current-month per-client totals remain available, but older months are not retained.

Resource notes on the current 1-vCPU / 1 GB VPS after CPU trimming: Prometheus ~50–80 MB, Grafana ~120–150 MB, cAdvisor ~40 MB, node_exporter ~7 MB, leaving ~250–280 MB available memory. Expect roughly 0.5–1 GB of Prometheus disk for 35 days of 1s/60s metrics (17 GB free). Watch memory headroom if adding more containers or Grafana load.

1. **Enable wg-easy metrics.** In the wg-easy Admin Panel, go to **General → Metrics**, enable **JSON metrics**, and set the **Bearer Password** to the same value as `WG_EASY_METRICS_TOKEN` in `.env`. (Prometheus text-format metrics are not needed.)
2. **Configure secrets.** Run `./generate-env.sh` (or copy `.env.example` to `.env` manually) to create any missing values:
   ```bash
   ./generate-env.sh
   ```
   The script generates `WG_EASY_METRICS_TOKEN`, generates `GRAFANA_ADMIN_PASSWORD`, defaults `GRAFANA_ADMIN_USER` to `admin`, and preserves any existing values. Set `WG_EASY_METRICS_TOKEN` to match the wg-easy Bearer Password. `.env` is gitignored and created with mode `0600`; `svc-start.sh` also makes it group-readable (`0640`) to `LLG_USER` so that user can run Compose via the Podman socket. Never commit real secrets.
3. **Prepare data directories and start the stack.** Run the permissions helper once as root so the non-root containers can write their bind mounts, then start Compose:
   ```bash
   sudo ./monitoring/prepare-data-dirs.sh
   sudo podman compose up -d --build
   ```
   `svc-start.sh` runs `generate-env.sh`, the data-directory helper, ACL setup, and Compose automatically when started as root.
4. **Expose Grafana.** The stack includes nginx-proxy-manager (`npm`); access its admin UI at `http://127.0.0.1:81` (for example through an SSH tunnel, or change the published admin port if needed). Add a proxy host for `grafana:3000` over HTTPS, using the same approach as the wg-easy admin UI. Log in with the Grafana admin credentials from `.env`; the **LLG Client Usage**, **LLG Client Monthly**, **LLG Host**, and **LLG Containers** dashboards are provisioned under the **LLG** folder.
5. **Metrics meaning.**
   - **Upload** is client → server; **download** is server → client.
   - `wire` includes FEC parity/overhead; `original` is the inner traffic. Overhead is `wire - original`. Do not add `wire` and `original` together.
   - Direct-WireGuard clients have `wire == original` (zero FEC overhead).
   - Counters measure UDP payload bytes only, not outer IP/UDP headers.
6. **Monthly totals.** The dashboard defaults to the current calendar month; Prometheus retains 35 days, so current-month totals work but historical months older than 35 days are not available.
7. **Best-effort accounting.** Exporter state is in-memory only. Small gaps are possible during an exporter or UDPspeeder outage or restart, and totals are not durable across outages.
8. **Security.** Prometheus, the exporter, `node_exporter`, and `cAdvisor` are internal-only and publish no host ports. Grafana requires login and is reachable only through the `wg` core network (nginx-proxy-manager).
9. **Post-deploy check.**
   - Open Prometheus internally (for example `podman exec llg-prometheus wget -qO- 'http://localhost:9090/api/v1/targets'`) and confirm `llg-exporter`, `node-exporter-fast`, `node-exporter-slow`, and `cadvisor-fast` are **up**.
   - Confirm the **LLG Host** and **LLG Containers** dashboards are populated, and **LLG Client Usage** still refreshes every 1s with bits/s live graphs.
   - Check `free -m` and `podman stats --no-stream` after startup to confirm memory remains healthy on the VPS.

## License

Original LLG server configuration/scripts are dual-licensed under the GNU AGPL-3.0-or-later or a commercial license; see `LICENSE` and `LICENSE-COMMERCIAL.md`. UDPspeeder remains under its own MIT license (`licenses/UDPspeeder-MIT.md`); wg-easy and container base images are distributed under their respective upstream licenses.
