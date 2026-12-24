#!/usr/bin/env bash
# Verify imports from a separate module. No generated framework, lab modules
# or broker connections are needed for this consumer.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export GOWORK=off GOTOOLCHAIN=local
cd "$tmp"
module=github.com/huangdijia/hyperf-go
go mod init example.org/consumer
go mod edit -go=1.26.0 -require="$module@v0.0.0" -replace="$module=$root"
cat > consumer_test.go <<'GO'
package consumer

import (
    "context"
    "errors"
    "encoding/json"
    "net/http/httptest"
    "time"
    "github.com/huangdijia/hyperf-go/src/graphql"
    "github.com/huangdijia/hyperf-go/src/websocket"
    "github.com/huangdijia/hyperf-go/src/socketio"
    "github.com/huangdijia/hyperf-go/src/scout"
    "github.com/huangdijia/hyperf-go/src/elasticsearch"
    "github.com/huangdijia/hyperf-go/src/viewengine"
    "net/http"
    "github.com/huangdijia/hyperf-go/src/discovery"
    "github.com/huangdijia/hyperf-go/src/governance"
    "github.com/huangdijia/hyperf-go/src/grpc"
    "github.com/huangdijia/hyperf-go/src/rpc"
    "github.com/huangdijia/hyperf-go/src/telemetry"
    "testing"

    "github.com/huangdijia/hyperf-go/src/dag"
    "github.com/huangdijia/hyperf-go/src/memory"
    "github.com/huangdijia/hyperf-go/src/process"
    "github.com/huangdijia/hyperf-go/src/queue"
    "github.com/huangdijia/hyperf-go/src/queue/kafka"
    "github.com/huangdijia/hyperf-go/src/queue/nats"
    "github.com/huangdijia/hyperf-go/src/queue/nsq"
    "github.com/huangdijia/hyperf-go/src/queue/outbox"
    "github.com/huangdijia/hyperf-go/src/queue/rabbit"
    "github.com/huangdijia/hyperf-go/src/queue/redisstream"
    "github.com/huangdijia/hyperf-go/src/schedule"
    "github.com/huangdijia/hyperf-go/src/task"
)

var (
    _ http.Handler = (*websocket.Server)(nil)
    _ http.Handler = (*socketio.Server)(nil)
    _ scout.Engine = (*elasticsearch.Client)(nil)
    _ queue.Driver = (*kafka.Driver)(nil)
    _ queue.Driver = (*nats.Driver)(nil)
    _ queue.Driver = (*nsq.Driver)(nil)
    _ queue.Driver = (*rabbit.Driver)(nil)
    _ queue.Driver = (*redisstream.Driver)(nil)
    _ memory.Counter = (*memory.Shared)(nil)
)

func TestExtensions(t *testing.T) {
    loader:=graphql.NewLoader(t.Context(),1,func(context.Context,[]string)(map[string]string,error){return map[string]string{"a":"<ok>"},nil})
    value,err:=loader.Load("a")()
    if err!=nil{t.Fatal(err)}
    v,err:=viewengine.Blade(map[string]string{"demo":"{{ $name }}"})
    if err!=nil{t.Fatal(err)}
    out,err:=v.Render("demo",map[string]any{"name":value})
    if err!=nil||out!="&lt;ok&gt;"{t.Fatal(out,err)}
}

func TestRPCConsumer(t *testing.T) {
    g, err := grpc.NewServer(grpc.ServerConfig{Plaintext:true})
    if err != nil { t.Fatal(err) }
    defer g.Stop()
    var spans telemetry.Recorder
    s,err := rpc.NewServer(time.Second,&spans)
    if err != nil {t.Fatal(err)}
    if err=s.Handle("/quote",func(context.Context,json.RawMessage)(any,error){ return "ok",nil });err!=nil{t.Fatal(err)}
    host:=httptest.NewServer(s)
    defer host.Close()
    pool:=discovery.New()
    if err=pool.Replace([]discovery.Node{{URL:host.URL}});err!=nil{t.Fatal(err)}
    c:=rpc.Client{Next:func()(string,error){n,e:=pool.Next();return n.URL,e},Timeout:time.Second,Recorder:&spans,Policy:governance.Policy{Attempts:2}}
    reply,err:=c.Call(t.Context(),rpc.Call{Method:"/quote",Params:[]any{},Idempotent:true})
    if err!=nil||string(reply.Result)!=`"ok"`||spans.Snapshot().Calls!=3{t.Fatal(reply,err)}
}

func TestConsumer(t *testing.T) {
    if outbox.Schema == "" { t.Fatal("missing embedded outbox schema") }
    var counter memory.Local
    var registry queue.Registry
    err := queue.Register(&registry, "count", func(ctx context.Context, id string, n int64) error {
        if id != "job-1" { return errors.New("job ID changed") }
        _, err := counter.Add(ctx, n)
        return err
    })
    if err != nil { t.Fatal(err) }
    w, err := queue.NewWorker(&registry, queue.Policy{})
    if err != nil { t.Fatal(err) }
    m, err := queue.NewMessage("job-1", "count", 7)
    if err != nil { t.Fatal(err) }
    g, err := dag.New(1, dag.Node{Name:"count", Run:func(ctx context.Context) error {
        return w.Handle(ctx, m)
    }})
    if err != nil { t.Fatal(err) }
    j, err := schedule.New(schedule.Config{Name:"consumer", Rule:"0 * * * *"}, func(ctx context.Context) error {
        _, err := g.Run(ctx)
        return err
    })
    if err != nil { t.Fatal(err) }
    pool, err := task.New(1)
    if err != nil { t.Fatal(err) }
    f, err := task.Submit(t.Context(), pool, func(ctx context.Context) (int64, error) {
        if err := j.RunOnce(ctx); err != nil { return 0, err }
        return counter.Load(ctx)
    })
    if err != nil { t.Fatal(err) }
    if err := pool.Shutdown(t.Context()); err != nil { t.Fatal(err) }
    if got, err := f.Wait(t.Context()); err != nil || got != 7 {
        t.Fatalf("count=%d, err=%v", got, err)
    }
    canceled, cancel := context.WithCancel(t.Context())
    cancel()
    report, err := process.Run(canceled, process.Config{Path:"unused"})
    if !errors.Is(err, context.Canceled) || report.Starts != 0 {
        t.Fatalf("canceled supervisor started a process: %+v %v", report, err)
    }
}
GO
# Resolve the consumer's own module graph, then require read-only builds.
go list -mod=mod -deps -test -f '{{.ImportPath}}' ./... > imports.txt
if grep -E '^github\.com/huangdijia/hyperf-go/src/(archive|labs)(/|$)' imports.txt; then
    echo "Unexpected dependency on a lab or archive" >&2
    exit 1
fi
go vet -mod=readonly ./...
go test -mod=readonly -race -count=1 -timeout=45s -v ./...
