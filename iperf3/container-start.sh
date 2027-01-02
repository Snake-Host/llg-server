#!/bin/sh
set -u

BIND="${IPERF3_BIND:-10.6.0.1}"
PORT="${IPERF3_PORT:-5201}"
BITRATE_LIMIT="${IPERF3_BITRATE_LIMIT:-1G}"

while :; do
    iperf3 -s -B "$BIND" -p "$PORT" --server-bitrate-limit "$BITRATE_LIMIT" && exit 0
    echo "iperf3: bind $BIND:$PORT not ready yet; retrying..." >&2
    sleep 1
done
