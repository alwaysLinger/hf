#!/usr/bin/env bash
# Creates a disposable consumer and test tables on the loopback MySQL fixture.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -o "$work/hf" ./src/cmd/hf
go mod download github.com/go-sql-driver/mysql filippo.io/edwards25519
export GOPROXY=off
"$work/hf" new "$work/client" example.org/store
cd "$work/client"
columns=id:int64,title:string,enabled:bool
"$work/hf" make model Product m9_generated_items "$columns"
"$work/hf" make migration 1 m9_generated_items "$columns"
"$work/hf" check .
go mod edit -require=github.com/go-sql-driver/mysql@v1.9.3
cat > generated_test.go <<'GO'
package main

import (
    "context"
    "database/sql"
    "testing"
    "time"
    _ "github.com/go-sql-driver/mysql"
    "github.com/huangdijia/hyperf-go/src/data"
    "github.com/huangdijia/hyperf-go/src/database"
    "github.com/huangdijia/hyperf-go/src/orm"
    "example.org/store/migrations"
    "example.org/store/models"
)

func TestGeneratedORM(t *testing.T){
    ctx,cancel:=context.WithTimeout(t.Context(),25*time.Second)
    defer cancel()
    pool,err:=sql.Open("mysql","m3:m3test@tcp(127.0.0.1:13306)/m3test?parseTime=true&timeout=4s")
    if err!=nil{t.Fatal(err)}
    defer pool.Close()
    db,err:=database.New(pool)
    if err!=nil{t.Fatal(err)}
    const history="m9_generated_history"
    plan:=[]database.Migration{migrations.V1()}
    if err=db.Migrate(ctx,history,plan);err!=nil{t.Fatal(err)}
    repo,err:=models.ProductRepository()
    if err!=nil{t.Fatal(err)}
    model,err:=orm.New(repo,orm.Options[models.Product,int64]{Key:func(p models.Product)int64{return p.ID}})
    if err!=nil{t.Fatal(err)}
    p:=models.Product{ID:9007199254740993,Title:"高州 O'Neil",Enabled:true}
    result:=db.Within(ctx,func(tx *data.Scope)error{return model.Create(ctx,tx,p)})
    if result.State!=data.Committed||result.Err!=nil{t.Fatal(result)}
    v,err:=model.Find(ctx,db,p.ID)
    if err!=nil||v!=p{t.Fatal(v,err)}
    if err=db.Rollback(ctx,history,plan);err!=nil{t.Fatal(err)}
    var remaining int
    if err=db.QueryRowContext(ctx,"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='m9_generated_items'").Scan(&remaining);err!=nil||remaining!=0{t.Fatal(remaining,err)}
    t.Log("generated MySQL migration up, ORM commit, exact int64 and Unicode readback, down confirmed")
}
GO
go test -mod=mod -race -count=1 -v -run '^TestGeneratedORM$' .
