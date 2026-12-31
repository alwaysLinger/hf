package hf

import (
	"testing"

	"github.com/hyperf/hf/internal/deptest"
)

func TestCoreDependencies(t *testing.T) {
	// telemetry -> queue is intentional. Neither core nor its consumers
	// should choose a concrete database or message transport.
	for _, pkg := range []string{"kernel", "web", "rpc", "queue"} {
		t.Run(pkg, func(t *testing.T) {
			deptest.Check(t, Framework+"/"+pkg,
				Framework, Framework+"/modules/...", Framework+"/interop/...", Framework+"/starter/...",
				Framework+"/example/...", Framework+"/weaving/example/...", Framework+"/hftest/...",
				Framework+"/cmd/...", Framework+"/internal/compiler/...", Framework+"/internal/aopcompiler/...",
				Framework+"/components/...", Framework+"/wired/...", Framework+"/web/session/...",
				"github.com/go-sql-driver/mysql/...", "github.com/redis/go-redis/...",
				"github.com/lib/pq/...", "github.com/mattn/go-sqlite3/...",
				"github.com/nats-io/nats.go/...", "github.com/nsqio/go-nsq/...",
				"github.com/rabbitmq/amqp091-go/...", "github.com/twmb/franz-go/...")
		})
	}
}

func TestORMDependencies(t *testing.T) {
	deptest.Check(t, Framework+"/orm", Framework+"/modelcache/...", "github.com/redis/go-redis/...")
}

func TestModelCacheDependencies(t *testing.T) {
	deptest.Check(t, Framework+"/modelcache", Framework+"/orm/...")
}
