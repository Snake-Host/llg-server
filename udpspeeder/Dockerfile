FROM docker.io/library/debian:trixie-slim AS build

RUN apt-get update \
    && apt-get install -y --no-install-recommends build-essential ca-certificates patch \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src

COPY udpspeeder-20261202.0.tar.gz /src/
COPY patches/0001-stats-export.patch /src/

RUN tar xzf udpspeeder-20261202.0.tar.gz --strip-components=1 \
    && patch -p1 < /src/0001-stats-export.patch \
    && touch git_version \
    && printf 'const char * const gitversion = "20261202.0";\n' > git_version.h \
    && sed -i 's/-ggdb//' makefile \
    && sed -i 's/-static//' makefile \
    && make

FROM docker.io/library/debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends libstdc++6 ca-certificates tmux \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 udpspeeder \
    && useradd --uid 10001 --gid 10001 --no-create-home --home-dir /home/udpspeeder --shell /bin/bash udpspeeder \
    && install -d -o udpspeeder -g udpspeeder /home/udpspeeder \
    && install -d -o udpspeeder -g udpspeeder -m 0755 /run/udpspeeder

COPY --from=build /src/speederv2 /usr/local/bin/speederv2
COPY container-start.sh /usr/local/bin/container-start.sh
COPY tmux.conf /etc/tmux.conf
RUN chmod 0755 /usr/local/bin/container-start.sh

ENV HOME=/home/udpspeeder

USER udpspeeder

ENTRYPOINT ["/usr/local/bin/container-start.sh"]
