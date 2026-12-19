#!/usr/bin/env bash
# Fetch the MSRTQps archives with several connections at once. A single
# connection to the Beijing endpoint runs at ~3 MiB/s, which is latency-bound
# rather than capped, so concurrent transfers multiply throughput.
set -uo pipefail

urls=${1:?usage: fetch_parallel.sh URL_LIST DEST_DIR [JOBS]}
dest=${2:?usage: fetch_parallel.sh URL_LIST DEST_DIR [JOBS]}
jobs=${3:-6}

cd "$dest" || exit 1
xargs -P "$jobs" -n 1 wget -c -nv --retry-connrefused --tries=0 --timeout=50 < "$urls"
