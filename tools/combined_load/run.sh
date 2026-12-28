#!/usr/bin/env bash
# Runs the combined-load list against a JetKVM bench (`short` by default;
# `--list=exit-node` for exit-node A/B benchmarking; `--list=full` for all).
#
#   tools/combined_load/run.sh <bench> [runner/run.mjs options]
#
# <bench> is a file in tools/benches/ (name without .env) or a path to one.
# Output goes to .e2e-out/combined-load/<bench>/.
set -euo pipefail
if [ $# -lt 1 ]; then
    sed -n 2,8p "$0" >&2
    exit 2
fi
bench="$1"; shift
root="$(cd "$(dirname "$0")/../.." && pwd)"
out="$root/.e2e-out/combined-load/$(basename "$bench" .env)"
# The machine that runs the tool is part of the measurement: wait while its
# 1-minute load is half its cores or more.
if [ -r /proc/loadavg ]; then
    while [ "$(cut -d. -f1 /proc/loadavg)" -ge "$(( $(nproc) / 2 ))" ]; do
        echo "tool machine busy (load $(cut -d' ' -f1 /proc/loadavg)), waiting" >&2
        sleep 10
    done
fi
exec node "$root/tools/combined_load/runner/run.mjs" "$bench" \
    --out="$out/$(date -u +%Y%m%dT%H%M%SZ)" "$@"
