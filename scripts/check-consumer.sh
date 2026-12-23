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
    _ queue.Driver = (*kafka.Driver)(nil)
    _ queue.Driver = (*nats.Driver)(nil)
    _ queue.Driver = (*nsq.Driver)(nil)
    _ queue.Driver = (*rabbit.Driver)(nil)
    _ queue.Driver = (*redisstream.Driver)(nil)
    _ memory.Counter = (*memory.Shared)(nil)
)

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
