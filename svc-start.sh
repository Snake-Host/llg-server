#!/bin/bash
# VPS startup helper (run as root).
# Generates missing .env secrets, prepares data directory ownership, grants an
# optional non-root user ACL access to the Podman socket and WireGuard config,
# then starts the stack. Override LLG_DIR/LLG_COMPOSE if your layout differs.
set -euo pipefail

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
LLG_DIR="${LLG_DIR:-$SCRIPT_DIR}"
LLG_COMPOSE="${LLG_COMPOSE:-$LLG_DIR/docker-compose.yml}"
LLG_USER="${LLG_USER-snake}"

if [ -x "$LLG_DIR/generate-env.sh" ]; then
  "$LLG_DIR/generate-env.sh"
elif [ -f "$LLG_DIR/generate-env.sh" ]; then
  /bin/bash "$LLG_DIR/generate-env.sh"
fi

if [ -n "$LLG_USER" ] && id "$LLG_USER" >/dev/null 2>&1; then
  LLG_GROUP=$(id -gn "$LLG_USER")
  if [ -f "$LLG_DIR/.env" ]; then
    chgrp "$LLG_GROUP" "$LLG_DIR/.env" 2>/dev/null || true
    chmod 0640 "$LLG_DIR/.env" 2>/dev/null || true
  fi
fi

LLG_DATA_PREP="$LLG_DIR/monitoring/prepare-data-dirs.sh"
if [ -f "$LLG_DATA_PREP" ]; then
  /bin/sh "$LLG_DATA_PREP"
fi

if [ -n "$LLG_USER" ] && id "$LLG_USER" >/dev/null 2>&1; then
  if [ -d /run/podman ]; then
    /usr/bin/setfacl -Rm "u:${LLG_USER}:rwX" /run/podman/
  fi
  if [ -d "$LLG_DIR/wg-easy/etc_wireguard" ]; then
    /usr/bin/setfacl -Rm "u:${LLG_USER}:rwX" "$LLG_DIR/wg-easy/etc_wireguard/"
  fi
fi

cd "$LLG_DIR"
/usr/bin/podman compose -f "$LLG_COMPOSE" up -d
