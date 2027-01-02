FROM docker.io/library/debian:trixie-slim AS build

RUN apt-get update \
    && apt-get install -y --no-install-recommends build-essential ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY iperf-3.22.2.tar.gz /src/

RUN tar xzf iperf-3.22.2.tar.gz --strip-components=1 \
    && ./configure --prefix=/usr/local --enable-static-bin --disable-shared \
    && make -j"$(nproc)" \
    && make install

FROM docker.io/library/debian:trixie-slim

RUN groupadd --gid 10002 iperf3 \
    && useradd --uid 10002 --gid 10002 --no-create-home --home-dir /home/iperf3 --shell /usr/sbin/nologin iperf3

COPY --from=build /usr/local/bin/iperf3 /usr/local/bin/iperf3
COPY container-start.sh /usr/local/bin/iperf3-entrypoint.sh
RUN chmod 0755 /usr/local/bin/iperf3-entrypoint.sh

USER iperf3

ENTRYPOINT ["/usr/local/bin/iperf3-entrypoint.sh"]
