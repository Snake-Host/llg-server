#!/bin/sh
set -eu

rules="${RULES:?RULES must be set to udpspeeder or wireguard}"

case "$rules" in
    udpspeeder|wireguard)
        ;;
    *)
        echo "limiter: unsupported RULES value: $rules" >&2
        exit 2
        ;;
esac

nft delete table inet llg_limit 2>/dev/null || true
nft -f "/etc/llg/${rules}.nft"

exec sleep infinity
