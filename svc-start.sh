#!/bin/bash
# VPS startup helper (run as root).
# Set LLG_USER to grant a non-root user ACL access to the Podman socket and
# WireGuard config directory. Override *_COMPOSE paths if your layout differs.
set -euo pipefail

LLG_COMPOSE="${LLG_COMPOSE:-/opt/LossLessGaming/docker-compose.yml}"
LLG_DATA_PREP="$(dirname "$LLG_COMPOSE")/monitoring/prepare-data-dirs.sh"
if [ -f "$LLG_DATA_PREP" ]; then
  /bin/sh "$LLG_DATA_PREP"
fi

if [ -n "${LLG_USER:-}" ]; then
  /usr/bin/setfacl -Rm "u:${LLG_USER}:rwX" /run/podman/
  /usr/bin/setfacl -Rm "u:${LLG_USER}:rwX" /etc/wireguard/
fi

/usr/bin/podman compose -f "${ADMIN_COMPOSE:-/opt/admin/docker-compose.yml}" up -d
/usr/bin/podman compose -f "$LLG_COMPOSE" up -d
