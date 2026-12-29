#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M32_RELAY SENTRY_DSN SENTRY_AUTH_TOKEN SENTRY_RELEASE SENTRY_ENVIRONMENT
tmp=$(mktemp -d)
relay=
receiver=
cleanup() {
  for pid in "$relay" "$receiver"; do
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi
  done
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
case "${1:-core}" in
  core)
    python3 .github/checks/core/check-tests.py
    tests=(TestSentryStreams TestSentryProvider TestSentryProviderRollback TestCPUProfile TestCPUProfileCancel
           TestSentryTransactionFlood TestSentryDropStats TestSentryShutdownDuringEncoding TestSentryConcurrentAccounting
           TestSentryParallelReuse TestSentryTransactionEncodingParity TestSentryTransactionEncodingLimits
           TestSentrySendConcurrency TestSentrySharedCooldown TestSentryConcurrentCheckIns TestSentryTransportFailure
           TestSentryEnvelope TestSentryHTTPTransaction TestSentryDiagnostics TestErrorReportingSignals TestSentryBackpressure TestSentryShutdown TestBridge TestReportFailures)
    ;;
  live)
    export M32_RELAY=1
    tests=(TestLiveSentryRelay)
    curl -fsSL --proto '=https' --retry 3 --max-time 180 \
      https://github.com/getsentry/relay/releases/download/26.12.2/relay-Linux-x86_64 -o "$tmp/relay"
    echo "bcbf3e9bb75e555fea3ce3c1aa6873a4485ccccc7b9fa45b482fdb64a374034c  $tmp/relay" | sha256sum -c -
    chmod 700 "$tmp/relay"
    mkdir "$tmp/sdk" "$tmp/config"
    cat >"$tmp/sdk/main.go" <<'GO'
package main

import (
	"context"
	"time"

	"github.com/getsentry/sentry-go"
)

func main() {
	if err := sentry.Init(sentry.ClientOptions{
		Dsn: "http://0123456789abcdef0123456789abcdef@127.0.0.1:18775/42",
		Environment: "test", Release: "sdk.1",
	}); err != nil {
		panic(err)
	}
	ctx := context.Background()
	sentry.NewLogger(ctx).Info().Emit("sdk.checkout")
	meter := sentry.NewMeter(ctx)
	meter.Count("sdk.orders", 3)
	meter.Gauge("sdk.depth", 12.5)
	meter.Distribution("sdk.latency", 42.125)
	if !sentry.Flush(10 * time.Second) {
		panic("SDK flush timeout")
	}
}
GO
    (
      cd "$tmp/sdk"
      go mod init example.invalid/relay-reference
      go get github.com/getsentry/sentry-go@v0.50.1
      go mod verify
      go build -mod=readonly -o "$tmp/reference" .
    )
    cat >"$tmp/config/config.yml" <<'YAML'
relay:
  mode: proxy
  host: 127.0.0.1
  port: 18775
  upstream: http://127.0.0.1:18774/
http:
  encoding: identity
YAML
    python3 .github/checks/services/sentry-receiver.py serve "$tmp" >"$tmp/receiver.log" 2>&1 &
    receiver=$!
    curl -fsS --retry 5 --retry-connrefused --retry-delay 1 http://127.0.0.1:18774/ >/dev/null
    env -i PATH="$PATH" HOME="$tmp" "$tmp/relay" --config "$tmp/config" run >"$tmp/relay.log" 2>&1 &
    relay=$!
    curl -sS --retry 12 --retry-connrefused --retry-delay 1 http://127.0.0.1:18775/api/relay/healthcheck/live/ >/dev/null ||
      { cat "$tmp/relay.log"; exit 1; }
    kill -0 "$receiver" "$relay"
    "$tmp/reference"
    ;;
  *) echo "usage: sentry.sh core|live" >&2; exit 2 ;;
esac
pattern=$(IFS='|'; echo "${tests[*]}")
go test -mod=readonly -race -count=1 -timeout=90s -v -run "^($pattern)$" \
  ./sentry ./telemetry/... ./web | tee "$tmp/results"
for name in "${tests[@]}"; do
  grep -qF -- "--- PASS: $name (" "$tmp/results" || { echo "missing pass: $name" >&2; exit 1; }
done
if [[ -n "$relay" ]]; then
  python3 .github/checks/services/sentry-receiver.py verify "$tmp" ||
    { cat "$tmp/receiver.log" "$tmp/relay.log"; exit 1; }
fi
