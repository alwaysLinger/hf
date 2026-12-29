package main

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/queue"
)

const endpoint = "https://shop.invalid/receipts?id=42"

func notify(ctx context.Context, client *http.Client, jobs queue.Publisher, bus *event.NamedDispatcher) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNoContent {
		return bus.Dispatch(ctx, "delivered", "42")
	}
	if res.StatusCode != http.StatusServiceUnavailable {
		return errors.New("unexpected receipt status")
	}
	msg, err := queue.NewMessage("42", "retry", "receipt")
	if err != nil {
		return err
	}
	return jobs.Publish(ctx, msg)
}

func TestNotify(t *testing.T) {
	tr := fake.NewTransport()
	if err := tr.Expect("POST", endpoint, fake.Reply{Status: 503}, fake.Reply{Status: 204}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: tr}
	jobs := fake.NewPublisher(nil)
	events, err := fake.NewEvents("delivered")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := notify(t.Context(), client, jobs, events.Bus()); err != nil {
			t.Fatalf("notification %d failed", i+1)
		}
		if n, ok := events.Count("delivered"); !ok || n != i {
			t.Fatalf("delivered = %d, registered = %v", n, ok)
		}
	}
	if err := tr.Verify(); err != nil {
		t.Fatal(err)
	}
	if sent := jobs.Published(); len(jobs.Attempts()) != 1 || len(sent) != 1 || sent[0].ID != "42" {
		t.Fatal("expected one retry for receipt 42")
	}
}
