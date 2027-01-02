#!/bin/sh
set -e

exec docker-entrypoint.sh /usr/bin/dumb-init node server/index.mjs
