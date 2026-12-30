package identity

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/web"
)

type Memo struct{ used atomic.Bool }
type Counts struct {
	Created, Released atomic.Int64
	Early             error
}

// A constructor that ignores the early error must not suppress later listeners.
func NewCounts(bus *event.NamedDispatcher) *Counts {
	return &Counts{Early: kernel.Publish(context.Background(), bus, &Visit{})}
}

//hyperf:event
type Visit struct{ Hits int }

//hyperf:listen
func Count(_ context.Context, v *Visit) error { v.Hits++; return nil }

//hyperf:provide scoped
func NewMemo(ctx context.Context, c *Counts) (*Memo, func() error, error) {
	c.Created.Add(1)
	return &Memo{}, func() error { c.Released.Add(1); return nil }, nil
}

func check(ctx context.Context, m *Memo, slot *di.Scoped[*Memo]) error {
	again, err := slot.Get(ctx)
	if err != nil {
		return err
	}
	if m != again || m.used.Swap(true) {
		return errors.New("inconsistent or reused memo")
	}
	return nil
}

//hyperf:command identify
func Command(ctx context.Context, _ []string, m *Memo, slot *di.Scoped[*Memo]) (string, error) {
	return "ok", check(ctx, m, slot)
}

//hyperf:route GET /identify
func HTTP(r *http.Request, m *Memo, slot *di.Scoped[*Memo]) (web.Response, error) {
	return web.Text(http.StatusOK, "ok"), check(r.Context(), m, slot)
}

//hyperf:provide
func Server() (*rpc.Server, error) { return rpc.NewServer(5*time.Second, nil) }

//hyperf:provide
func Registry() *queue.Registry { return new(queue.Registry) }

type Message struct {
	Text string `json:"text"`
}

//hyperf:rpc /identify
func RPC(ctx context.Context, in Message, m *Memo, slot *di.Scoped[*Memo]) (Message, error) {
	return in, check(ctx, m, slot)
}

//hyperf:job identify
func Job(ctx context.Context, _ string, _ Message, m *Memo, slot *di.Scoped[*Memo]) error {
	return check(ctx, m, slot)
}
