#!/bin/sh
set -e

# Prefer the proxy/admin network route for wg-easy egress instead of the
# LossLessGaming internal network (10.42.42.1), keeping VPN forwarding on the
# NAT-capable proxy bridge regardless of interface naming/order.
gwdev=$(ip route show default | awk '$3 != "10.42.42.1" {print $3, $5; exit}')
gw=${gwdev%% *}
dev=${gwdev##* }
if [ -n "$gwdev" ] && [ -n "$gw" ] && [ -n "$dev" ]; then
    ip route replace default via "$gw" dev "$dev" metric 50
fi

exec docker-entrypoint.sh /usr/bin/dumb-init node server/index.mjs
