package checkout

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/huangdijia/hyperf-go/src/configcenter"
	"github.com/huangdijia/hyperf-go/src/data"
	"github.com/huangdijia/hyperf-go/src/discovery"
	"github.com/huangdijia/hyperf-go/src/governance"
	"github.com/huangdijia/hyperf-go/src/rpc"
	"github.com/huangdijia/hyperf-go/src/telemetry"
	"github.com/huangdijia/hyperf-go/src/web"
)

type OrderRPC struct {
	server   *rpc.Server
	client   rpc.Client
	traces   *telemetry.Recorder
	pool     *discovery.Pool
	registry discovery.Registry
	refresh  func(context.Context) error
}

func orderID(params json.RawMessage) (string, error) {
	var id string
	if len(params) > 0 && params[0] == '[' {
		var args []string
		if json.Unmarshal(params, &args) == nil && len(args) == 1 {
			id = args[0]
		}
	} else if fields, e := rpc.Object(params); e == nil && len(fields) == 1 {
		_ = json.Unmarshal(fields["id"], &id)
	}
	return validateOrderID(id)
}

func validateOrderID(id string) (string, error) {
	n, e := strconv.ParseUint(id, 10, 64)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != id {
		return "", &rpc.Error{Code: rpc.InvalidParams, Message: "Invalid order id"}
	}
	return id, nil
}

func applyNodes(pool *discovery.Pool, raw []byte) error {
	var nodes []discovery.Node
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&nodes) != nil || nodes == nil || d.Decode(new(any)) != io.EOF {
		return errors.New("rpc: expected array of nodes")
	}
	return pool.Replace(nodes)
}

// Static endpoints or a single authoritative remote source. Refresh happens
// within the incoming request budget. No background goroutine needs disposal.
func (g *OrderRPC) configure() error {
	nodes, etcd, consul, nacos := os.Getenv("HF_RPC_NODES"), os.Getenv("HF_RPC_ETCD"), os.Getenv("HF_RPC_CONSUL"), os.Getenv("HF_RPC_NACOS")
	n := 0
	for _, v := range []string{nodes, etcd, consul, nacos} {
		if v != "" {
			n++
		}
	}
	if n > 1 {
		return errors.New("rpc: choose one discovery source")
	}
	if nodes != "" {
		return applyNodes(g.pool, []byte(nodes))
	}
	if etcd != "" {
		center, e := configcenter.New(configcenter.Etcd{URL: etcd, Key: "/hyperf/orders/nodes"}, func(_ context.Context, s configcenter.Snapshot) error { return applyNodes(g.pool, s.Data) })
		if e != nil {
			return e
		}
		g.refresh = func(ctx context.Context) error { _, e := center.Refresh(ctx); return e }
	} else if consul != "" || nacos != "" {
		var r discovery.Registry
		var e error
		if consul != "" {
			r, e = discovery.NewConsul(discovery.Config{Endpoint: consul})
		} else {
			r, e = discovery.NewNacos(discovery.Config{Endpoint: nacos})
		}
		if e != nil {
			return e
		}
		g.registry = r
		g.refresh = func(ctx context.Context) error { return g.pool.Refresh(ctx, r, "orders") }
	}
	return nil
}

//hyperf:provide
func NewOrderRPC(db *sql.DB) (*OrderRPC, func() error, error) {
	traces := new(telemetry.Recorder)
	server, err := rpc.NewServer(2*time.Second, traces)
	if err != nil {
		return nil, nil, err
	}
	g := &OrderRPC{server: server, traces: traces, pool: discovery.New()}
	if err = g.configure(); err != nil {
		return nil, nil, err
	}
	transport := &http.Transport{MaxIdleConnsPerHost: 8, MaxConnsPerHost: 16, IdleConnTimeout: 30 * time.Second, ForceAttemptHTTP2: true}
	release := func() error { transport.CloseIdleConnections(); return nil }
	breaker, _ := governance.NewBreaker(3, 5*time.Second)
	bucket, _ := governance.NewBucket(100, 20)
	g.client = rpc.Client{Next: func() (string, error) { n, e := g.pool.Next(); return n.URL, e }, Timeout: 1500 * time.Millisecond, Transport: transport, Recorder: traces,
		Policy: governance.Policy{Attempts: 2, Backoff: 20 * time.Millisecond, Bucket: bucket, Breaker: breaker}}
	err = server.Handle("/order/find", func(ctx context.Context, p json.RawMessage) (any, error) {
		id, e := orderID(p)
		if e != nil {
			return nil, e
		}
		row, e := data.Read(ctx, db, id)
		if e != nil {
			return nil, e
		}
		if row == nil {
			return nil, &rpc.Error{Code: 404, Message: "Order not found", Data: json.RawMessage(`{"reason":"absent"}`)}
		}
		return row, nil
	})
	if err != nil {
		return nil, release, err
	}
	err = server.Handle("/order/quote", func(ctx context.Context, p json.RawMessage) (any, error) {
		id, e := orderID(p)
		if e != nil {
			return nil, e
		}
		row, e := data.Read(ctx, db, id)
		if e != nil {
			return nil, e
		}
		if row == nil {
			return nil, &rpc.Error{Code: 404, Message: "Order not found"}
		}
		reply, e := g.remote(ctx, "/pricing/quote", map[string]string{"id": row.ID, "amount": row.Amount})
		if e != nil {
			return nil, e
		}
		return reply.Result, nil
	})
	if err == nil {
		err = registerSummary(server, db, nil)
	}
	return g, release, err
}
func (g *OrderRPC) remote(parent context.Context, path string, p any) (rpc.Reply, error) {
	ctx, cancel := context.WithTimeout(parent, g.client.Timeout)
	defer cancel()
	if g.refresh != nil {
		if e := g.refresh(ctx); e != nil {
			return rpc.Reply{}, e
		}
	}
	return g.client.Call(ctx, rpc.Call{Method: path, Params: p, Idempotent: true})
}

//hyperf:route POST /rpc
func OrderCall(req *http.Request, g *OrderRPC) (web.Response, error) {
	b, e := io.ReadAll(http.MaxBytesReader(nil, req.Body, rpc.MaxBytes))
	if e != nil {
		return web.Text(413, "Request too large"), nil
	}
	return web.Response{Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: g.server.RespondHTTP(req, b)}, nil
}

//hyperf:route GET /rpc-metrics
func RPCMetrics(req *http.Request, g *OrderRPC) (web.Response, error) {
	stats := g.traces.Snapshot()
	// The example only exposes individual spans under an explicit lab switch.
	if os.Getenv("HF_RPC_DEBUG") != "1" {
		stats.Spans = nil
	}
	b, e := json.Marshal(stats)
	return web.Response{Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: b}, e
}

//hyperf:command rpc-find
func RPCFind(ctx context.Context, args []string, g *OrderRPC) (string, error) {
	if len(args) != 2 {
		return "", errors.New("usage: shop rpc-find ORDER_ID REQUEST_ID")
	}
	b, _ := json.Marshal([]string{args[0]})
	if _, e := orderID(b); e != nil {
		return "", e
	}
	ctx = telemetry.With(ctx, telemetry.Meta{RequestID: args[1]})
	reply, e := g.remote(ctx, "/order/find", map[string]string{"id": args[0]})
	if e != nil {
		return "", e
	}
	out, e := json.Marshal(reply)
	return string(out), e
}

//hyperf:command rpc-tcp
func RPCTCP(ctx context.Context, args []string, g *OrderRPC) (string, error) {
	if len(args) != 1 || !strings.HasPrefix(args[0], "127.0.0.1:") {
		return "", errors.New("usage: shop rpc-tcp 127.0.0.1:PORT")
	}
	ln, e := net.Listen("tcp4", args[0])
	if e != nil {
		return "", e
	}
	fmt.Println("LISTEN", ln.Addr())
	return "stopped", stopResult(ctx, g.server.ServeTCP(ctx, ln, 32, 5*time.Second))
}
