#!/bin/sh
# Create host directories backing the monitoring bind mounts with the ownership
# expected by each container. Run as root; svc-start.sh calls this automatically.
set -eu

if [ "$(id -u)" -ne 0 ]; then
    echo "prepare-data-dirs.sh must be run as root" >&2
    exit 1
fi

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
DATA_DIR="$ROOT_DIR/monitoring/data"

install -d -m 0755 "$DATA_DIR"

# udpspeeder runs as UID/GID 10001; the exporter (65532) reads snapshots.
install -d -m 0755 -o 10001 -g 10001 "$DATA_DIR/udpspeeder-stats"

# Prometheus image runs as nobody (65534:65534).
install -d -m 0750 -o 65534 -g 65534 "$DATA_DIR/prometheus"

# Grafana image runs as grafana (472:0).
install -d -m 0750 -o 472 -g 0 "$DATA_DIR/grafana"
