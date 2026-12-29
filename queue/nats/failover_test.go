package nats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	js "github.com/nats-io/nats.go"
)

// Only run on the isolated loopback in .github/checks/messaging/failover-nats.sh. The leader is
// chosen by JetStream, not by which process the client happens to dial.
func TestM38JetStreamFailover(t *testing.T) {
	if os.Getenv("M38_NATS") != "1" {
		t.Skip("requires isolated JetStream cluster")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	await := func(label string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", label, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	nodes := make(map[string]*os.Process)
	for i := range 3 {
		name := fmt.Sprintf("node%d", i)
		var routes []string
		for j := range 3 {
			if i != j {
				routes = append(routes, fmt.Sprintf("nats://127.0.0.1:%d", 6222+j))
			}
		}
		cmd := exec.Command("/nats-server", "-js", "-sd", t.TempDir(), "-n", name,
			"-a", "127.0.0.1", "-p", fmt.Sprint(4222+i), "--cluster_name", "m38",
			"--cluster", fmt.Sprintf("nats://127.0.0.1:%d", 6222+i), "--routes", strings.Join(routes, ","))
		var log bytes.Buffer
		cmd.Stdout, cmd.Stderr = &log, &log
		check(cmd.Start())
		t.Cleanup(func() {
			cmd.Process.Kill()
			cmd.Wait()
			if t.Failed() {
				t.Log(log.String())
			}
		})
		nodes[name] = cmd.Process
	}
	cfg := Config{URL: "nats://127.0.0.1:4222", Stream: "ORDERS", Durable: "billing", Subject: "orders.created"}
	var conn *js.Conn
	await("NATS startup", func() bool {
		var err error
		conn, err = js.Connect(cfg.URL, js.Timeout(time.Second), js.NoReconnect())
		return err == nil
	})
	defer conn.Close()
	admin, err := conn.JetStream(js.MaxWait(2 * time.Second))
	check(err)
	var leader string
	await("three stream replicas", func() bool {
		s, err := admin.AddStream(&js.StreamConfig{Name: cfg.Stream, Subjects: []string{cfg.Subject}, Storage: js.FileStorage, Replicas: 3})
		if err != nil || s.Cluster == nil || len(s.Cluster.Replicas) != 2 {
			return false
		}
		leader = s.Cluster.Leader
		return nodes[leader] != nil
	})
	_, err = admin.AddConsumer(cfg.Stream, &js.ConsumerConfig{
		Durable: cfg.Durable, FilterSubject: cfg.Subject, AckPolicy: js.AckExplicitPolicy,
		Replicas: 3, MaxAckPending: 1, AckWait: 2 * time.Second,
	})
	check(err)
	// Keep the old client's connection alive so its late ACK actually reaches
	// the new leader. A dead client connection would prove nothing here.
	if leader == "node0" {
		cfg.URL = "nats://127.0.0.1:4223"
	}
	cfg.Options = []js.Option{js.NoReconnect()}
	old, err := New(cfg)
	check(err)
	defer old.Close()
	var published, delivered []string
	publish := func(d *Driver, id string) {
		t.Helper()
		job, err := queue.NewMessage(id, "charge", id)
		check(err)
		check(d.Publish(ctx, job))
		published = append(published, id)
	}
	publish(old, "A")
	publish(old, "B")
	publish(old, "C")
	record := func(job queue.Message) {
		t.Helper()
		if job.Name != "charge" || string(job.Payload) != fmt.Sprintf("%q", job.ID) {
			t.Fatal(job)
		}
		delivered = append(delivered, job.ID)
	}
	info := func() *js.ConsumerInfo {
		t.Helper()
		c, err := old.stream.ConsumerInfo(cfg.Stream, cfg.Durable)
		check(err)
		return c
	}
	floor := func() {
		t.Helper()
		c := info()
		if c.AckFloor.Stream != 4 || c.AckFloor.Consumer != 5 || c.NumAckPending != 0 || c.NumPending != 0 {
			t.Fatalf("unexpected durable progress: %+v", c)
		}
	}
	await("replicated stream and durable", func() bool {
		ready := func(c *js.ClusterInfo) bool {
			return c != nil && len(c.Replicas) == 2 && c.Replicas[0].Current && c.Replicas[1].Current
		}
		s, err := old.stream.StreamInfo(cfg.Stream)
		return err == nil && ready(s.Cluster) && ready(info().Cluster)
	})
	var late *js.Subscription
	stale, stop := context.WithCancel(ctx)
	defer stop()
	err = old.Consume(stale, func(_ context.Context, job queue.Message) error {
		record(job)
		if job.ID == "A" {
			return nil
		}
		if !slices.Equal(delivered, []string{"A", "B"}) {
			t.Fatal("before election", delivered)
		}
		s, err := old.stream.StreamInfo(cfg.Stream)
		check(err)
		c := info()
		if s.Cluster.Leader != leader || s.State.Msgs != 3 || c.AckFloor.Stream != 1 || c.NumAckPending != 1 {
			t.Fatal("unexpected state before failover", s.Cluster, s.State, c)
		}
		check(nodes[leader].Kill())
		var elected string
		await("stream and consumer election", func() bool {
			s, err := old.stream.StreamInfo(cfg.Stream)
			if err != nil || s.Cluster == nil || s.Cluster.Leader == leader || nodes[s.Cluster.Leader] == nil {
				return false
			}
			elected = s.Cluster.Leader
			c, err := old.stream.ConsumerInfo(cfg.Stream, cfg.Durable)
			return err == nil && c.Cluster != nil && c.Cluster.Leader != leader && nodes[c.Cluster.Leader] != nil
		})
		t.Logf("stream leader %s killed with B pending, elected %s", leader, elected)
		next, err := New(cfg)
		check(err)
		defer next.Close()
		publish(next, "D")
		run, done := context.WithCancel(ctx)
		defer done()
		err = next.Consume(run, func(_ context.Context, m queue.Message) error {
			record(m)
			if m.ID == "D" {
				done()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) || !slices.Equal(delivered, []string{"A", "B", "B", "C", "D"}) {
			t.Fatalf("unexpected takeover deliveries=%v err=%v", delivered, err)
		}
		floor()
		// Observe B's first delivery ACK on the wire, after the takeover.
		late, err = old.conn.SubscribeSync("$JS.ACK.>")
		check(err)
		check(old.conn.Flush())
		stop()
		return nil // The old driver now sends its synchronous ACK for B.
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("late ACK", err)
	}
	ack, err := late.NextMsg(2 * time.Second)
	check(err)
	if string(ack.Data) != "+ACK" || !strings.Contains(ack.Subject, ".ORDERS.billing.1.2.2.") {
		t.Fatalf("unexpected late ACK: %s %s", ack.Subject, ack.Data)
	}
	floor()
	s, err := old.stream.StreamInfo(cfg.Stream)
	check(err)
	if s.State.Msgs != uint64(len(published)) {
		t.Fatalf("published=%v stored=%d", published, s.State.Msgs)
	}
	for i, id := range published {
		raw, err := old.stream.GetMsg(cfg.Stream, uint64(i+1))
		check(err)
		m, err := queue.Decode(raw.Data)
		check(err)
		if m.ID != id {
			t.Fatalf("stream sequence %d got %q want %q", i+1, m.ID, id)
		}
	}
	t.Logf("published=%v delivered=%v late ACK preserved stream floor=4, consumer floor=5, pending=0", published, delivered)
}
