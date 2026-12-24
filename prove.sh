#!/bin/bash
# Shows on real machines what forkaudit does, from nothing.
# usage: ./prove.sh
#          logs in to one copy of a Redis with the password of the other, and then
#          compares what copies of five programs give, with the agent and without
#        ./prove.sh <image> [--ask <command>] [--command <command>] [--env NAME=value]
#          compares what copies of a program of your own give
# Without a cluster in VIRTAX_API, setup.sh makes one of this computer first.
set -euo pipefail
cd "$(dirname "$0")"
if [ -z "${VIRTAX_API:-}" ]; then
  [ -f ~/virtax/env ] || ./setup.sh
  . ~/virtax/env
fi
[ -d cli/node_modules ] || (cd cli && npm install --no-audit --no-fund --loglevel error)
if [ $# -gt 0 ]; then exec node cli/forkaudit.js check "$@"; fi
exec node cli/demo/prove.js
