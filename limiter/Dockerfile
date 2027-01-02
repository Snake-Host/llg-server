FROM docker.io/library/debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends nftables \
    && rm -rf /var/lib/apt/lists/*

COPY entrypoint.sh /usr/local/bin/limiter-entrypoint.sh
COPY udpspeeder.nft wireguard.nft /etc/llg/

RUN chmod 0755 /usr/local/bin/limiter-entrypoint.sh /etc/llg

ENTRYPOINT ["/usr/local/bin/limiter-entrypoint.sh"]
