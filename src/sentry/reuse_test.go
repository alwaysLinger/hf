package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

// Force one simultaneous connection per worker twice. The standard default
// of two idle connections causes a redial between the waves.
func TestSentryParallelReuse(t *testing.T) {
	const workers = 8
	type reply struct {
		peer, id string
	}
	entered, resume := make(chan reply, workers), make(chan struct{}, workers)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := local(t, workers, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		lines := bytes.Split(data, []byte{'\n'})
		var header struct {
			ID string `json:"event_id"`
		}
		var event struct {
			ID string `json:"event_id"`
		}
		if err != nil || len(lines) != 4 || json.Unmarshal(lines[0], &header) != nil ||
			json.Unmarshal(lines[2], &event) != nil || len(header.ID) != 32 || header.ID != event.ID ||
			r.ContentLength != int64(len(data)) || !strings.Contains(r.Header.Get("X-Sentry-Auth"), "sentry_key=public") {
			t.Error("invalid transaction")
			return
		}
		entered <- reply{r.RemoteAddr, header.ID}
		select {
		case <-resume:
			w.WriteHeader(http.StatusAccepted)
		case <-ctx.Done():
			t.Error("delivery blocked")
		}
	})
	if err := c.SetSendConcurrency(workers); err != nil {
		t.Fatal(err)
	}
	tx := telemetry.With(ctx, telemetry.Meta{Traceparent: parent[:54] + "1"})
	seen := make(map[string]bool)
	peers := make(map[string]bool)
	for wave := range 2 {
		for range workers {
			c.Transaction(tx, "op", func(context.Context) error { return nil })
		}
		for range workers {
			select {
			case call := <-entered:
				if seen[call.id] {
					t.Fatal("reused event ID")
				}
				seen[call.id] = true
				peers[call.peer] = true
			case <-ctx.Done():
				t.Fatal("missing concurrent delivery")
			}
		}
		for range workers {
			resume <- struct{}{}
		}
		waitForSender(t, func() bool {
			sent, dropped := c.Stats()
			return sent == uint64((wave+1)*workers) && dropped == 0
		})
	}
	if err := c.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if len(peers) != workers {
		t.Fatalf("expected %d connections to be reused, opened %d", workers, len(peers))
	}
}
