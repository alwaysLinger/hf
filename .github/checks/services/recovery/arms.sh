#!/usr/bin/env bash
set -euo pipefail
umask 077
[[ "$M5_DISCOVERY_CONSUL" == http://127.0.0.1:* ]]
work=$(mktemp -d)
pid=""
cleanup() {
    if [[ -n "$pid" ]]; then
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
export REC_REDIS="$work/jobs.sock"
"$REC_REDIS_SERVER" --bind 127.0.0.1 --port 0 --unixsocket "$REC_REDIS" --unixsocketperm 700 --dir "$work" --save '' --appendonly no >"$REC_BASE/redis.log" 2>&1 &
pid=$!
for _ in {1..100}; do
    kill -0 "$pid"
    if [[ -S "$REC_REDIS" ]]; then break; fi
    sleep .05
done
[[ -S "$REC_REDIS" ]]
for arm in control fault; do
    export REC_ARM="$arm" REC_OUT="$REC_BASE/$arm" REC_SERVICE="recovery-$arm"
    mkdir "$REC_OUT"
    echo "starting $REC_PROFILE $arm"
    # Keep the driver inside the launcher process group for early termination.
    timeout --foreground -k 5s 180s "$REC_BASE/recovery" driver "$REC_PROFILE"
done
