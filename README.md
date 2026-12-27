# LLG Server

Self-hostable VPS stack for [LossLessGaming (LLG)](https://github.com/Snake-Host/llg): **wg-easy** (WireGuard + management UI) and **UDPspeeder** in one Podman/Docker Compose project.

The client connects its UDPspeeder tiers to this server on UDP ports `33820`–`33827` and uses host UDP `33819` for direct WireGuard tunnels.

## Layout (on the VPS: `/opt/LossLessGaming`)

- `docker-compose.yml` — single compose file (`name: LossLessGaming`) with both services:
  - **wg-easy** — publishes UDP `33819:33819/udp` on the host for direct WireGuard tunnels, listens on the internal `losslessgaming_wg` network (`10.42.42.42:33819`), and uses the external `proxy` network for its admin UI. Set `ListenPort = 33819` in its persistent `wg0.conf`.
  - **udpspeeder** — publishes UDP `33820`–`33827` and forwards internally to `10.42.42.42:33819`.
    - Tiers in the single container (tmux session `udpspeeder`, windows T0–T7):
      - T0 `33820` `1:0`
      - T1 `33821` `1:1`
      - T2 `33822` `1:5`
      - T3 `33823` `1:10`
      - T4 `33824` `1:20`
      - T5 `33825` `1:50`
      - T6 `33826` `1:100`
      - T7 `33827` `1:200`
- `udpspeeder/` — Dockerfile, container entrypoint, tmux config, and the UDPspeeder source tarball.
- `wg-easy/etc_wireguard/` — persistent WireGuard config/database (`wg0.conf`, `wg-easy.db`; generated on the VPS, contains private keys — keep secret and never commit).
- `wg-easy/entrypoint.sh` — container entrypoint wrapper that prefers the proxy/admin network route for VPN egress regardless of interface ordering.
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
4. Copy or run the startup helper (for example `cp vps-start.sh /opt/vps-start.sh`), then run:
   ```bash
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

Create a WireGuard client config from wg-easy, save the standard client config as `wireguard.conf`, and import it in the LLG client. The client endpoint must match your VPS address and port. Client UDPspeeder tiers connect to your VPS address (for example `203.0.113.10`) on ports `33820` (T0) and `33821`–`33827` (T1–T7). Direct WireGuard tunnels use host UDP `33819`; wg-easy and udpspeeder talk internally over `10.42.42.42:33819`.

## License

Original LLG server configuration/scripts are dual-licensed under the GNU AGPL-3.0-or-later or a commercial license; see `LICENSE` and `LICENSE-COMMERCIAL.md`. UDPspeeder remains under its own MIT license (`licenses/UDPspeeder-MIT.md`); wg-easy and container base images are distributed under their respective upstream licenses.
