#!/usr/bin/env bash
# Service probes only target isolated, disposable local instances.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M9_LIVE M9_PG M9_PHP M9_MSSQL M8_LIVE M8_PHP M3_LIVE M3_INJECT
unset HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_ORDER_DIR HF_RPC_NODES HF_RPC_ETCD HF_RPC_NACOS HF_RPC_CONSUL HF_RPC_DEBUG HF_PORTAL_TENANT HF_AUDIT_JOBS
go version
case "${1:-core}" in
    core)
        go test -mod=readonly -race -count=1 -v ./{database,orm,orm/modelcache,cmd/hf} \
            -run '^Test(DialectSQL|InvalidDialectQuery|PoolRouting|MappingAndJSON|Relations|BatchWindows|InvalidMapping|SchemaWorkflow|SchemaRejections)$'
        ;;
    live)
        export M9_LIVE=1 M3_DB_PORT=13306
        go test -mod=readonly -race -count=1 -v ./{database,orm,orm/modelcache,modules/products} \
            -run '^TestLive(DialectQuery|ORM|ModelCache|Products)$'
        (cd labs/dialects && go test -mod=readonly -race -count=1 -v -run '^TestMySQL$' .)
        bash .github/checks/data/orm-generated.sh
        ;;
    php)
        : "${HYPERF_PHP_HOME:?provide the isolated PHP runtime}"
        M9_PHP=1 M3_DB_PORT=13306 go test -mod=readonly -race -count=1 -v ./orm -run '^TestHyperfModel$'
        ;;
    postgres)
        cd labs/dialects
        M9_PG=1 go test -mod=readonly -race -count=1 -v -run '^Test(SQLite|PostgreSQL)$' .
        ;;
    sqlserver)
        # The caller provides an already licensed test database on 127.0.0.1:11433.
        : "${MSSQL_SA_PASSWORD:?provide the disposable SQL Server password}"
        root=$PWD
        work=$(mktemp -d)
        trap 'rm -rf -- "$work"' EXIT
        cp labs/dialects/{dialects_test.go,go.mod,go.sum} "$work/"
        cd "$work"
        go mod edit -replace="github.com/hyperf/hf=$root" -require=github.com/microsoft/go-mssqldb@v1.9.3
        printf 'package dialects\nimport _ "github.com/microsoft/go-mssqldb"\n' > driver_test.go
        M9_MSSQL=1 go test -mod=mod -race -timeout=150s -count=1 -v -run '^TestSQLServer$' .
        go mod verify
        ;;
    *) echo 'usage: bash .github/checks/data/orm-check.sh [core|live|php|postgres|sqlserver]' >&2;exit 2 ;;
esac
