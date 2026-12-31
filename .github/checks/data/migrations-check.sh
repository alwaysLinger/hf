#!/usr/bin/env bash
# All live probes require disposable, local services.
set -euo pipefail
cd "$(dirname "$0")/../../.."
unset M10_LIVE M10_PHP M10_EXIT_FIXTURE M10_REPLICA M10_REPLICA_PASSWORD HF_MYSQL_DSN
unset M9_LIVE M9_PG M9_PHP M9_MSSQL M8_LIVE M8_PHP M3_LIVE M3_INJECT
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_RPC_NODES HF_RPC_ETCD HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_DEBUG HF_PORTAL_TENANT HF_AUDIT_JOBS
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
go version
case "${1:-core}" in
    core)
        go test -mod=readonly -race -count=1 -v ./{database,orm,orm/modelcache,cmd/hf} \
            -run '^Test(TransactionalPlan|UpdateColumns|PositionScope|PoolRouting|Dirty|InvalidationBounds|IntrospectMapping|IntrospectInput)$'
        ;;
    live)
        M10_LIVE=1 M9_LIVE=1 M3_DB_PORT=13306 go test -mod=readonly -race -count=1 -v \
            ./{orm,orm/modelcache,modules/products} -run '^TestLive(Dirty|Invalidations|Products)$'
        bash .github/checks/data/migrations-introspect.sh
        ;;
    php)
        : "${HYPERF_PHP_HOME:?provide the isolated PHP runtime}"
        M10_PHP=1 M3_DB_PORT=13306 go test -mod=readonly -race -count=1 -v ./orm -run '^TestHyperfDirty$'
        ;;
    dialects)
        cd labs/dialects
        M9_PG=1 go test -mod=readonly -race -count=1 -v -run '^Test(Migration|Partial)(SQLite|PostgreSQL)$' .
        ;;
    replica)
        bash .github/checks/data/data-boundaries.sh replica
        ;;
    *) echo 'usage: bash .github/checks/data/migrations-check.sh [core|live|php|dialects|replica]' >&2;exit 2 ;;
esac
