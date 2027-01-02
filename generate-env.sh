#!/bin/bash
# Ensure .env exists and contains the required monitoring secrets.
# Existing non-placeholder values are preserved; missing/empty/change-me values
# are generated. Run as root (svc-start.sh calls this automatically).
set -euo pipefail

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ENV_FILE="${ENV_FILE:-$SCRIPT_DIR/.env}"

touch "$ENV_FILE"
chmod 0600 "$ENV_FILE" 2>/dev/null || true

get_value() {
  local key=$1
  awk -v key="$key" '
    BEGIN { FS = "="; found = 0 }
    $1 == key {
      sub(/^[^=]*=/, "")
      value = $0
      found = 1
    }
    END { if (found) print value }
  ' "$ENV_FILE"
}

set_value() {
  local key=$1 value=$2 tmp
  tmp=$(mktemp "${ENV_FILE}.XXXXXX")
  awk -v key="$key" -v value="$value" '
    $0 ~ ("^" key "=") { print key "=" value; found = 1; next }
    { print }
    END { if (!found) print key "=" value }
  ' "$ENV_FILE" > "$tmp"
  cat "$tmp" > "$ENV_FILE"
  rm -f "$tmp"
}

generate_hex() {
  local bytes=$1
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  else
    od -An -N"$bytes" -tx1 /dev/urandom | tr -d ' \n'
  fi
}

needs_value() {
  local value=$1
  [ -z "$value" ] || [ "$value" = "change-me" ]
}

current=$(get_value WG_EASY_METRICS_TOKEN)
if needs_value "$current"; then
  set_value WG_EASY_METRICS_TOKEN "$(generate_hex 24)"
fi

current=$(get_value GRAFANA_ADMIN_USER)
if needs_value "$current"; then
  set_value GRAFANA_ADMIN_USER "admin"
fi

current=$(get_value GRAFANA_ADMIN_PASSWORD)
if needs_value "$current"; then
  set_value GRAFANA_ADMIN_PASSWORD "$(generate_hex 16)"
fi
