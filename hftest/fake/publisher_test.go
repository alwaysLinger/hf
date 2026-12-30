package fake_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue"
)

func TestPublisherResults(t *testing.T) {
	busy := errors.New("busy")
	results := []error{busy, nil}
	p := fake.NewPublisher(results...)
	results[0] = nil
	var publisher queue.Publisher = p
	m := queue.Message{ID: "r1", Name: "refund", Generation: 4, Payload: []byte(`{"amount":25}`)}
	for _, want := range []error{busy, nil, fake.ErrUnexpectedCall} {
		if err := publisher.Publish(t.Context(), m); !errors.Is(err, want) {
			t.Fatalf("Publish = %v, want %v", err, want)
		}
	}
	m.Payload[0] = '!'
	m.Payload = []byte(`{"amount":25}`)
	want := []fake.PublishAttempt{
		{Message: m, Err: busy}, {Message: m}, {Message: m, Err: fake.ErrUnexpectedCall},
	}
	check := func() {
		t.Helper()
		if !reflect.DeepEqual(p.Attempts(), want) || !reflect.DeepEqual(p.Published(), []queue.Message{m}) {
			t.Fatal("unexpected attempts or published messages", p.Attempts(), p.Published())
		}
	}
	check()
	attempts, published := p.Attempts(), p.Published()
	attempts[0].Message.Payload[0] = '!'
	attempts[1].Err = busy
	published[0].ID = "changed"
	published[0].Payload[0] = '?'
	check()
}

func TestPublisherValidation(t *testing.T) {
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	p := fake.NewPublisher(nil)
	m := queue.Message{ID: "x", Name: "job", Payload: []byte("1")}
	invalid := m
	invalid.Payload = []byte("{")
	for _, tc := range []struct {
		ctx  context.Context
		msg  queue.Message
		want error
	}{
		{canceled, m, context.Canceled},
		{ctx, invalid, queue.ErrInvalid},
		{ctx, m, nil},
		{ctx, m, fake.ErrUnexpectedCall},
	} {
		if err := p.Publish(tc.ctx, tc.msg); err != tc.want {
			t.Fatalf("Publish = %v, want %v", err, tc.want)
		}
	}
	want := []fake.PublishAttempt{
		{Message: m, Err: context.Canceled}, {Message: invalid, Err: queue.ErrInvalid},
		{Message: m}, {Message: m, Err: fake.ErrUnexpectedCall},
	}
	if !reflect.DeepEqual(p.Attempts(), want) || !reflect.DeepEqual(p.Published(), []queue.Message{m}) {
		t.Fatal(p.Attempts(), p.Published())
	}
	other := fake.NewPublisher()
	for range 2 {
		if err := other.Publish(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if len(other.Published()) != 2 || len(p.Published()) != 1 {
		t.Fatal("duplicate IDs or independent publishers shared state")
	}
	if err := other.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestPublisherVerify(t *testing.T) {
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	m := queue.Message{ID: "private-id", Name: "job", Payload: []byte(`"private-body"`)}
	p := fake.NewPublisher(fake.ErrUnexpectedCall, nil)
	if err := p.Publish(ctx, m); err != fake.ErrUnexpectedCall {
		t.Fatal(err)
	}
	for range 2 {
		err := p.Verify()
		if err == nil || errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "private") {
			t.Fatal("expected one unused result", err)
		}
	}
	if err := p.Publish(ctx, m); err != nil {
		t.Fatal(err)
	}
	// Invalid or canceled attempts do not exhaust the sequence, even at its end.
	_ = p.Publish(canceled, m)
	_ = p.Publish(ctx, queue.Message{})
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	_ = p.Publish(ctx, m) // The caller swallowed the excess call.
	before := p.Attempts()
	for range 2 {
		if err := p.Verify(); !errors.Is(err, fake.ErrUnexpectedCall) || strings.Contains(err.Error(), "private") {
			t.Fatal("expected excess call", err)
		}
	}
	if !reflect.DeepEqual(before, p.Attempts()) || len(p.Published()) != 1 {
		t.Fatal("Verify changed publisher state")
	}
}

func TestPublisherConcurrent(t *testing.T) {
	results := make([]error, 16)
	for i := range results {
		if i%2 == 0 {
			results[i] = errors.New("busy")
		}
	}
	p := fake.NewPublisher(results...)
	var group sync.WaitGroup
	for i := range results {
		group.Go(func() {
			m := queue.Message{ID: "x", Name: "job", Generation: uint64(i), Payload: []byte("1")}
			_ = p.Publish(t.Context(), m)
			_ = p.Verify()
			p.Attempts()[0].Message.Payload[0] = '2'
			if sent := p.Published(); len(sent) != 0 {
				sent[0].Payload[0] = '3'
			}
		})
	}
	group.Wait()
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	got := p.Attempts()
	if len(got) != len(results) {
		t.Fatal("attempt count", len(got))
	}
	seen := make(map[uint64]bool)
	var accepted []queue.Message
	for i, attempt := range got {
		m := attempt.Message
		if seen[m.Generation] || m.Generation >= 16 || string(m.Payload) != "1" || attempt.Err != results[i] {
			t.Fatal("unexpected attempt", i, attempt)
		}
		seen[m.Generation] = true
		if attempt.Err == nil {
			accepted = append(accepted, m)
		}
	}
	if !reflect.DeepEqual(p.Published(), accepted) {
		t.Fatal("published messages out of order")
	}
}
