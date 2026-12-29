package kafka

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/queue"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestDeliveryFence(t *testing.T) {
	var f deliveryFence
	commits := 0
	commit := func() error { commits++; return nil }
	revoke := func() { f.revoke(t.Context(), nil, nil) }
	nop := func() {}
	m := queue.Message{}
	err := f.handle(t.Context(), m, func(ctx context.Context, _ queue.Message) error {
		revoke()
		if !errors.Is(context.Cause(ctx), ErrRevoked) {
			t.Fatal("missing revocation signal")
		}
		return nil
	}, nop, commit)
	if !errors.Is(err, ErrRevoked) || commits != 0 {
		t.Fatal(err, commits)
	}
	err = f.handle(t.Context(), m, func(context.Context, queue.Message) error {
		t.Fatal("started after revocation")
		return nil
	}, revoke, commit)
	if !errors.Is(err, ErrRevoked) || commits != 0 {
		t.Fatal(err, commits)
	}
	sentinel := errors.New("retry")
	err = f.handle(t.Context(), m, func(context.Context, queue.Message) error { return sentinel }, nop, commit)
	if !errors.Is(err, sentinel) || commits != 0 {
		t.Fatal(err, commits)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = f.handle(ctx, m, func(context.Context, queue.Message) error { cancel(); return nil }, nop, commit)
	if err != nil || commits != 1 {
		t.Fatal("successful stop", err, commits)
	}
}

func TestLivePartitionTransfer(t *testing.T) {
	if os.Getenv("M30_LIVE") != "1" {
		t.Skip("requires disposable Kafka")
	}
	testPartitionTransfer(t, []string{"127.0.0.1:19092"})
}

func TestM38KafkaFailover(t *testing.T) {
	if os.Getenv("M38_KAFKA") != "1" {
		t.Skip("run .github/checks/messaging/failover-kafka.sh inside its private network")
	}
	testPartitionTransfer(t, []string{"broker1:9092", "broker2:9092", "broker3:9092"})
}

func awaitLeader(t *testing.T, ctx context.Context, admin *kadm.Client, topic string, previous kadm.PartitionDetail) kadm.PartitionDetail {
	t.Helper()
	for {
		meta, err := admin.Metadata(ctx, topic)
		part := meta.Topics[topic].Partitions[0]
		if err == nil && part.Err == nil && len(part.Replicas) == 3 && slices.Contains(part.ISR, part.Leader) {
			if len(previous.ISR) == 0 && len(part.ISR) == 3 {
				return part
			}
			if len(previous.ISR) == 3 && len(part.ISR) == 2 && !slices.Contains(part.ISR, previous.Leader) && part.LeaderEpoch > previous.LeaderEpoch {
				return part
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("leader election after %+v: got %+v (%v)", previous, part, err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func testPartitionTransfer(t *testing.T, brokers []string) {
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	name := "transfer-" + rand.Text()
	cfg := Config{Brokers: brokers, Topic: name, Group: name}
	old, err := New(cfg)
	check(err)
	defer old.Close()
	admin := kadm.NewClient(old.producer)
	created, err := admin.CreateTopic(ctx, 1, int16(len(brokers)), nil, name)
	check(err)
	check(created.Err)
	ids := []string{"first", "second"}
	if len(brokers) == 3 {
		ids = append(ids, "third", "fourth")
	}
	publish := func(offset int) {
		t.Helper()
		m, err := queue.NewMessage(ids[offset], "charge", 75+offset)
		check(err)
		check(old.Publish(ctx, m))
	}
	publish(0)
	publish(1)
	entered := make(chan struct{})
	revoked := make(chan error, 1)
	resume := make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	result := make(chan error, 1)
	go func() {
		result <- old.ConsumeRebalancing(ctx, func(work context.Context, m queue.Message) error {
			if m.ID != ids[0] || m.Name != "charge" || string(m.Payload) != "75" {
				return errors.New("unexpected initial offset")
			}
			close(entered)
			<-work.Done()
			revoked <- context.Cause(work)
			<-resume
			return nil // Late success must not rewind the peer's commit.
		})
	}()
	defer release()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case err := <-result:
		t.Fatal("first consumer exited", err)
	case <-entered:
	}
	if len(brokers) == 3 {
		// The script kills only the container for the observed partition
		// leader, while the original handler is still holding offset 0.
		before := awaitLeader(t, ctx, admin, name, kadm.PartitionDetail{})
		fmt.Printf("M38-stop-broker=%d\n", before.Leader)
		after := awaitLeader(t, ctx, admin, name, before)
		t.Logf("leader %d -> %d, epoch %d -> %d, ISR %v -> %v",
			before.Leader, after.Leader, before.LeaderEpoch, after.LeaderEpoch, before.ISR, after.ISR)
		publish(2)
		publish(3)
	}
	// Range orders classic group member IDs by client prefix. The new
	// member sorts before the default kgo ID and gets the only partition.
	peer, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ClientID("000-peer"),
		kgo.ConsumerGroup(name), kgo.ConsumeTopics(name), kgo.Balancers(kgo.RangeBalancer()),
		kgo.DisableAutoCommit(), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	check(err)
	defer peer.Close()
	for offset, want := range ids {
		for {
			fetch := peer.PollRecords(ctx, 1)
			check(ctx.Err())
			if errs := fetch.Errors(); len(errs) > 0 {
				t.Fatal(errs[0].Err)
			}
			records := fetch.Records()
			if len(records) == 0 {
				continue
			}
			r := records[0]
			m, err := queue.Decode(r.Value)
			check(err)
			if r.Partition != 0 || r.Offset != int64(offset) || m.ID != want || string(r.Key) != want ||
				m.Name != "charge" || string(m.Payload) != fmt.Sprint(75+offset) {
				t.Fatal(r.Partition, r.Offset, m.ID)
			}
			check(peer.CommitRecords(ctx, r))
			t.Logf("peer committed ID=%s partition=0 offset=%d", m.ID, r.Offset)
			break
		}
	}
	select {
	case why := <-revoked:
		if !errors.Is(why, ErrRevoked) {
			t.Fatal(why)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkOffset := func() {
		t.Helper()
		offsets, err := admin.FetchOffsets(ctx, name)
		check(err)
		got, ok := offsets.Lookup(name, 0)
		if !ok || got.Err != nil || got.At != int64(len(ids)) {
			t.Fatal("unexpected group offset", offsets)
		}
	}
	checkOffset()
	release()
	select {
	case err := <-result:
		if !errors.Is(err, ErrRevoked) {
			t.Fatal("late result accepted", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkOffset()
	ends, err := admin.ListEndOffsets(ctx, name)
	check(err)
	if end, ok := ends.Lookup(name, 0); !ok || end.Err != nil || end.Offset != int64(len(ids)) {
		t.Fatal("unexpected log end", ends)
	}
	t.Logf("partition=0 peer consumed IDs %v; group offset before and after late success=%d", ids, len(ids))
}
