package probe

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/web"
)

type Stamp struct {
	ID  int64
	Tag string
}
type Ticket = *stamp
type Current = di.Scoped[Ticket]
type Payload struct {
	Input string `json:"input"`
}
type Verdict struct {
	Output string `json:"output"`
}
type stamp = privateStamp
type privateStamp = Stamp
type JobRegistry = queue.Registry
type RPCServer = rpc.Server
type payload = Payload
type reply = Verdict
type Word = string
type Request = http.Request

var seq atomic.Int64

func ConfigProvider() map[string]any { return map[string]any{} }

//hyperf:provide scoped
func PerCall(ctx context.Context, c *config.Repository) (*stamp, func() error, error) {
	id := seq.Add(1)
	tag := c.Get("app.name", "")
	fmt.Printf("open %d %v\n", id, tag)
	return &Stamp{id, fmt.Sprint(tag)}, func() error { fmt.Printf("release %d\n", id); return nil }, nil
}

//hyperf:provide
func Jobs() *JobRegistry { return &queue.Registry{} }

//hyperf:provide
func RPC() (*RPCServer, error) { return rpc.NewServer(2*time.Second, nil) }
func verify(ctx context.Context, entry string, a *Stamp, b Ticket, c *Current) (string, error) {
	u, err := c.Get(ctx)
	if err != nil {
		return "", err
	}
	if a != b || b != u {
		return "", fmt.Errorf("wrong identity for %s: %p %p %p", entry, a, b, u)
	}
	s := fmt.Sprintf("%s %d %s", entry, a.ID, a.Tag)
	fmt.Println(s)
	return s, nil
}

//hyperf:job proof.job
func Job(ctx context.Context, id string, in payload, a *stamp, b Ticket, c *Current) error {
	_, err := verify(ctx, "job", a, b, c)
	return err
}

//hyperf:rpc proof.rpc
func Call(ctx context.Context, in Payload, a *Stamp, b Ticket, c *Current) (reply, error) {
	line, err := verify(ctx, "rpc", a, b, c)
	return Verdict{line}, err
}

//hyperf:route GET /proof
func Route(r *Request, a *Stamp, b Ticket, c *Current) (web.Response, error) {
	line, err := verify(r.Context(), "http", a, b, c)
	return web.Text(200, line), err
}

//hyperf:command proof
func Proof(ctx context.Context, args []Word, a *Stamp, b Ticket, c *Current, registry *queue.Registry, server *rpc.Server) (string, error) {
	if _, err := verify(ctx, "command", a, b, c); err != nil {
		return "", err
	}
	w, err := queue.NewWorker(registry, queue.Policy{})
	if err != nil {
		return "", err
	}
	for i := 1; i < 3; i++ {
		msg, err := queue.NewMessage(fmt.Sprint(i), "proof.job", Payload{})
		if err != nil {
			return "", err
		}
		if err := w.Handle(ctx, msg); err != nil {
			return "", err
		}
		response := server.Dispatch(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"proof.rpc","params":{"input":"value"}}`))
		if response.Failure != nil {
			return "", fmt.Errorf("dispatch: %v", response.Failure)
		}
	}
	return "done", nil
}
