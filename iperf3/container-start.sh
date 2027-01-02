#!/bin/sh
set -eu

PUBLIC_BIND="${IPERF3_PUBLIC_BIND:-10.42.42.42}"
TUNNEL_BIND="${IPERF3_TUNNEL_BIND:-10.6.0.1}"
PORT="${IPERF3_PORT:-5201}"
BITRATE_LIMIT="${IPERF3_BITRATE_LIMIT:-1G}"

pids=""

cleanup() {
    for pid in $pids; do
        kill "$pid" 2>/dev/null || true
    done
    for pid in $pids; do
        wait "$pid" 2>/dev/null || true
    done
}

trap 'cleanup; exit 0' TERM INT

iperf3 -s -B "$PUBLIC_BIND" -p "$PORT" --server-bitrate-limit "$BITRATE_LIMIT" &
pids="$pids $!"
iperf3 -s -B "$TUNNEL_BIND" -p "$PORT" --server-bitrate-limit "$BITRATE_LIMIT" &
pids="$pids $!"

while :; do
    alive=0
    for pid in $pids; do
        if kill -0 "$pid" 2>/dev/null; then
            alive=$((alive + 1))
        fi
    done
    if [ "$alive" -ne 2 ]; then
        cleanup
        exit 1
    fi
    sleep 1
done
