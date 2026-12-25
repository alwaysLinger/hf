package kafka

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/queue"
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
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	name := "transfer-" + rand.Text()
	cfg := Config{Brokers: []string{"127.0.0.1:19092"}, Topic: name, Group: name}
	old, err := New(cfg)
	check(err)
	defer old.Close()
	admin := kadm.NewClient(old.producer)
	created, err := admin.CreateTopic(ctx, 1, 1, nil, name)
	check(err)
	check(created.Err)
	for _, id := range []string{"first", "second"} {
		m, err := queue.NewMessage(id, "charge", 75)
		check(err)
		check(old.Publish(ctx, m))
	}
	entered := make(chan struct{})
	revoked := make(chan error, 1)
	resume := make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	result := make(chan error, 1)
	go func() {
		result <- old.ConsumeRebalancing(ctx, func(work context.Context, m queue.Message) error {
			if m.ID != "first" {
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
	// Range orders classic group member IDs by client prefix. The new
	// member sorts before the default kgo ID and gets the only partition.
	peer, err := kgo.NewClient(kgo.SeedBrokers(cfg.Brokers...), kgo.ClientID("000-peer"),
		kgo.ConsumerGroup(name), kgo.ConsumeTopics(name), kgo.Balancers(kgo.RangeBalancer()),
		kgo.DisableAutoCommit(), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	check(err)
	defer peer.Close()
	for offset, want := range []string{"first", "second"} {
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
			if r.Partition != 0 || r.Offset != int64(offset) || m.ID != want {
				t.Fatal(r.Partition, r.Offset, m.ID)
			}
			check(peer.CommitRecords(ctx, r))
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
		if !ok || got.Err != nil || got.At != 2 {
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
	t.Log("partition=0 peer consumed offsets 0,1; group offset before and after late success=2")
}
