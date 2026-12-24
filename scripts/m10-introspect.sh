#!/usr/bin/env bash
# Test a standalone hf binary and independent consumer on a fresh loopback fixture.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset HF_MYSQL_DSN
work=$(mktemp -d)
cleanup() {
    chmod -R u+w "$work"
    rm -rf -- "$work"
}
trap cleanup EXIT
module=github.com/huangdijia/hyperf-go
version=$(cat VERSION)
go mod download golang.org/x/mod github.com/go-sql-driver/mysql filippo.io/edwards25519
go run ./src/internal/modproxy . "$work/proxy" "$version"
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOPROXY=none GONOSUMDB="$module" GOMODCACHE="$work/cache" GOBIN="$work"
cd "$work"
go install -trimpath "$module/src/cmd/hf@$version"
"$work/hf" new "$work/client" example.org/shop
cd "$work/client"
go mod edit -require=github.com/go-sql-driver/mysql@v1.9.3
mkdir fixture
cat > fixture/main.go <<'GO'
package main

import (
    "database/sql"
    "os"
    _ "github.com/go-sql-driver/mysql"
)

func main() {
    db, err := sql.Open("mysql", os.Getenv("HF_MYSQL_DSN"))
    if err != nil { panic(err) }
    defer db.Close()
    for _, statement := range os.Args[1:] {
        if _, err = db.Exec(statement); err != nil { panic(err) }
    }
}
GO
go build -mod=mod -o "$work/fixture" ./fixture
export HF_MYSQL_DSN="m3:m3test@tcp(127.0.0.1:13306)/m3test?parseTime=true&timeout=4s"
base="m10_items_${RANDOM}_$$"
"$work/fixture" \
  "CREATE TABLE $base (title VARCHAR(80) NOT NULL, id BIGINT UNSIGNED PRIMARY KEY, stock BIGINT NOT NULL, enabled BOOLEAN NOT NULL, status TINYINT(1) NOT NULL, created_at DATETIME(6) NOT NULL, deleted_at DATETIME(6) NULL) DEFAULT CHARSET=utf8mb4" \
  "CREATE TABLE ${base}_compound (a INT NOT NULL, b INT NOT NULL, PRIMARY KEY(a,b))" \
  "CREATE TABLE ${base}_decimal (id INT PRIMARY KEY, price DECIMAL(10,2) NOT NULL)" \
  "CREATE TABLE ${base}_unique (id INT NOT NULL UNIQUE, title VARCHAR(30) NOT NULL)"
trap '"$work/fixture" "DROP TABLE $base, ${base}_compound, ${base}_decimal, ${base}_unique"; cleanup' EXIT
export HF_TEST_GO="$(command -v go)"
cat > "$work/go" <<'CHECK'
#!/usr/bin/env bash
if [[ -v HF_MYSQL_DSN ]]; then echo 'DSN reached Go' >&2;exit 1;fi
exec "$HF_TEST_GO" "$@"
CHECK
chmod +x "$work/go"
export PATH="$work:$PATH"
"$work/hf" make model --from-db Product "$base" --bool=enabled
cp models/product_model.go "$work/original"
expect_error() {
    local msg=$1
    shift
    if "$work/hf" make model --from-db "$@" >"$work/error" 2>&1; then
        echo "unexpected successful generation" >&2
        exit 1
    fi
    grep -Fq "$msg" "$work/error"
    if grep -Fq 'do-not-print' "$work/error"; then exit 1; fi
}
expect_error 'refusing to replace' Product "$base"
expect_error 'composite primary keys' Invalid "${base}_compound"
expect_error 'unsupported mapping' Invalid "${base}_decimal"
expect_error 'declared primary key' Invalid "${base}_unique"
expect_error 'missing or not visible' Invalid "${base}_missing"
HF_MYSQL_DSN='do-not-print' expect_error 'MySQL inspection failed' Invalid "$base"
cmp "$work/original" models/product_model.go
test ! -e models/invalid_model.go
test ! -e migrations
"$work/hf" check .
echo "hf installed from module archive; DSN absent in Go build and check children"
cat > generated_test.go <<'GO'
package main

import (
    "database/sql"
    "testing"
    "time"
    _ "github.com/go-sql-driver/mysql"
    "example.org/shop/models"
)

func TestIntrospectedModel(t *testing.T) {
    db, err := sql.Open("mysql", "m3:m3test@tcp(127.0.0.1:13306)/m3test?parseTime=true&timeout=4s")
    if err != nil { t.Fatal(err) }
    defer db.Close()
    repo, err := models.ProductRepository()
    if err != nil { t.Fatal(err) }
    p := models.Product{
        ID:18446744073709551614, Title:"深圳 O'Neil", Stock:-9007199254740993,
        Enabled:true, Status:2, CreatedAt:time.Date(2026,1,2,3,4,5,123456000,time.UTC),
    }
    ctx:=t.Context()
    if err=repo.Insert(ctx,db,p.ID,p);err!=nil{t.Fatal(err)}
    check:=func(){
        got,err:=repo.Find(ctx,db,p.ID)
        if err!=nil||got!=p{t.Fatal(got,err)}
    }
    check()
    p.DeletedAt=sql.NullTime{Time:p.CreatedAt.Add(time.Hour),Valid:true}
    if n,err:=repo.Update(ctx,db,p.ID,p);err!=nil||n!=1{t.Fatal(n,err)}
    check()
    t.Log("existing MySQL table: exact uint64/int64, Unicode, bool, numeric tinyint=2, microseconds, NULL and non-NULL time")
}
GO
env -u HF_MYSQL_DSN go test -mod=readonly -race -count=1 -v -run '^TestIntrospectedModel$' .
echo 'refused overwrite, compound key, unique-only index, decimal and missing table; DSN redacted'
