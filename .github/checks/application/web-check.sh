#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
unset M11_PHP HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_API_READER HF_API_WRITER
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0 PYTHONDONTWRITEBYTECODE=1
go version
case "${1:-core}" in
    core)
        go test -race -mod=readonly -count=1 -v ./web ./kernel \
            -run '^Test(NamedRouter|ErrorHeaders|RouterProvider|Access|RateLimit|Upload|Bind|JSONExceptions|GroupedRoutes|ParserPrecedesRouting|ClientDisconnect|RecoveryAndOrderedExceptionHandlers)'
        ;;
    php)
        : "${HYPERF_PHP_HOME:?provide the isolated Hyperf runtime}"
        "$HYPERF_PHP_HOME/bin/php" -r 'printf("PHP %s / Swoole %s\n",PHP_VERSION,SWOOLE_VERSION);'
        M11_PHP=1 go test -race -mod=readonly -count=1 -v ./web -run '^TestHyperf(Router|Binding|Upload)$'
        ;;
    demo)
        root=$PWD
        work=$(mktemp -d)
        trap 'rm -rf -- "$work"' EXIT
        go build -mod=readonly -o "$work/hf" ./cmd/hf
        cd "$work"
        export GOPROXY=off GOMODCACHE="$work/empty-modcache"
        ./hf new app example.org/notebook
        ./hf make api desk app
        cp app/wired/manifest.json before
        if ./hf make api desk app >existing.log 2>&1; then exit 1; fi
        if ./hf make api second app >duplicate.log 2>&1; then exit 1; fi
        grep -Fq 'duplicate binding *github.com/hyperf/hf/web.Router' duplicate.log
        [[ ! -e app/modules/second ]]
        cmp before app/wired/manifest.json
        echo "duplicate API provider rolled back; original manifest retained"
        ./hf check app
        mv app moved
        (cd moved && go vet -mod=readonly ./... && go test -race -count=1 -mod=readonly ./... && go build -race -trimpath -mod=readonly -o ../notebook .)
        mkdir runtime
        mv notebook runtime
        cd runtime
        python3 "$root/.github/checks/application/web-flow.py"
        ;;
    *) echo "usage: bash .github/checks/application/web-check.sh [core|php|demo]" >&2; exit 2 ;;
esac
