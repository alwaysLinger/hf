package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/rpc"
	"github.com/hyperf/hf/telemetry"
)

type value struct {
	ID    string
	PID   int
	Quote int
}
type receipt struct {
	ID, Mode, Trace string
	PID             int
	At              int64
}

func backend() {
	l := listen()
	raw := openLog("receipts")
	app := openLog("executions")
	flow := openLog("peer-wire")
	server, e := rpc.NewServer(time.Second, telemetry.NewRecorder())
	fail(e)
	fail(server.Handle("catalog.read", func(ctx context.Context, b json.RawMessage) (any, error) {
		var v struct{ ID string }
		fail(json.Unmarshal(b, &v))
		md := telemetry.Current(ctx)
		require(v.ID == md.RequestID, "metadata mismatch")
		flow.put(stamp{v.ID + " execute", time.Now().UnixNano()})
		result := value{v.ID, os.Getpid(), 731}
		app.put(result)
		return result, nil
	}))
	var mode atomic.Value
	mode.Store("ok")
	mux := http.NewServeMux()
	mux.HandleFunc("/rpc", func(w http.ResponseWriter, r *http.Request) {
		defer func() { flow.put(stamp{r.Header.Get("X-Request-ID") + " finish", time.Now().UnixNano()}) }()
		current := mode.Load().(string)
		raw.put(receipt{r.Header.Get("X-Request-ID"), current, r.Header.Get("Traceparent"), os.Getpid(), time.Now().UnixNano()})
		switch current {
		case "503":
			readBody(r.Body)
			http.Error(w, "unavailable", 503)
		case "timeout":
			readBody(r.Body)
			select {
			case <-r.Context().Done():
				flow.put(stamp{r.Header.Get("X-Request-ID") + " cancel", time.Now().UnixNano()})
			case <-time.After(time.Second):
				http.Error(w, "late", 504)
			}
		default:
			server.ServeHTTP(w, r)
		}
	})
	mux.HandleFunc("/_mode", func(w http.ResponseWriter, r *http.Request) {
		next := r.URL.Query().Get("value")
		require(next == "ok" || next == "503" || next == "timeout", "invalid fault")
		mode.Store(next)
		w.WriteHeader(204)
	})
	mux.HandleFunc("/_drain", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-server.BeginHTTPDrain():
			mode.Store("drain")
			w.WriteHeader(204)
		case <-r.Context().Done():
			return
		}
	})
	c, e := discovery.NewConsul(discovery.Config{Endpoint: consulURL})
	fail(e)
	v := discovery.Instance{Service: service, ID: service, Node: discovery.Node{URL: "http://" + l.Addr().String() + "/rpc", Weight: 1}}
	// The native one-member group verifies ownership during registration and shutdown.
	reg, e := discovery.RegisterGroup(context.Background(), c, []discovery.Instance{v})
	fail(e)
	mux.HandleFunc("/_withdraw", func(w http.ResponseWriter, _ *http.Request) { fail(reg.Close()); w.WriteHeader(204) })
	serve("peer", mux, l, func(context.Context) error { return reg.Close() })
}
