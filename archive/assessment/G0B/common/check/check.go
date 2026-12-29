// Package check contains the identical acceptance oracle for every adapter.
package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	core "g0b.local/common"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type key struct{}
type logEntry struct {
	kind, op, id, trace string
	err                 error
}

var offline = errors.New("offline")

type probe struct {
	sync.Mutex
	entries []logEntry
	saved   map[string]bool
}

func (p *probe) add(ctx context.Context, k, op, id string, e error) {
	trace, _ := ctx.Value(key{}).(string)
	p.entries = append(p.entries, logEntry{k, op, id, trace, e})
}
func (p *probe) Save(c context.Context, op, id string) (bool, error) {
	p.Lock()
	defer p.Unlock()
	p.add(c, "save", op, id, nil)
	if id == "fail" {
		return false, offline
	}
	if id == "wait" {
		<-c.Done()
		return false, c.Err()
	}
	if p.saved == nil {
		p.saved = map[string]bool{}
	}
	fresh := !p.saved[id]
	p.saved[id] = true
	return fresh, nil
}
func (p *probe) Changed(c context.Context, r core.Result) {
	p.Lock()
	defer p.Unlock()
	p.add(c, "change", r.Operation, r.ID, nil)
}
func (p *probe) Audit(c context.Context, op, id string, e error) {
	p.Lock()
	defer p.Unlock()
	p.add(c, "audit", op, id, e)
}

type Factory func(core.Store, core.Observer) core.App

func call(a core.App, ctx context.Context, method, path, body string) (int, core.Result, string) {
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.HTTP.ServeHTTP(w, req)
	var res core.Result
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	return w.Code, res, w.Body.String()
}

const path = "/v1/leads"

func Run(t *testing.T, newApp Factory, v int) {
	for _, test := range []string{"submit", "duplicate", "invalid", "malformed", "backend", "canceled", "deadline", "wrongMethod", "unknown", "isolation", "version", "consumer", "cross", "retry", "consumeError", "consumeCancel", "retryError"} {
		if v == 1 && (test == "consumer" || test == "cross" || test == "retry" || strings.HasPrefix(test, "consume") || test == "retryError") {
			continue
		}
		t.Run(test, func(t *testing.T) {
			p := new(probe)
			a := newApp(p, p)
			ctx := context.WithValue(context.Background(), key{}, test)
			id := "L"
			op := "submit"
			method := "POST"
			url := path
			status := 200
			var e error
			doSave, change, audit := true, true, true
			switch test {
			case "version":
				if (a.Consume == nil) != (v == 1) {
					t.Fatal("Consume version")
				}
				if v == 2 {
					return
				}
				url += "/retry"
				status = 404
				doSave, change, audit = false, false, false
			case "invalid":
				id = ""
				e = core.ErrInvalid
				status = 422
				doSave, change = false, false
			case "malformed":
				status = 400
				doSave, change, audit = false, false, false
			case "backend", "consumeError", "retryError":
				id = "fail"
				e = offline
				status = 503
				change = false
			case "canceled", "consumeCancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				e = context.Canceled
				status = 504
				doSave, change = false, false
			case "deadline":
				id = "wait"
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 80*time.Millisecond)
				defer cancel()
				e = context.DeadlineExceeded
				status = 504
				change = false
			case "wrongMethod", "unknown":
				if test == "wrongMethod" {
					method = "GET"
				} else {
					url += "/bad"
				}
				status = 404
				doSave, change, audit = false, false, false
			case "isolation":
				q := new(probe)
				b := newApp(q, q)
				done := make(chan bool, 2)
				for i, app := range []core.App{a, b} {
					go func() {
						for n := 0; n < 8; n++ {
							k := fmt.Sprintf("%d-%d", i, n)
							code, out, _ := call(app, ctx, "POST", path, `{"id":"`+k+`"}`)
							if code != 200 || out != (core.Result{ID: k, Changed: true, Operation: "submit"}) {
								done <- false
								return
							}
						}
						done <- true
					}()
				}
				for range 2 {
					if !<-done {
						t.Error("parallel call")
					}
				}
				for i, rec := range []*probe{p, q} {
					if len(rec.entries) != 24 {
						t.Fatal("cross-instance count", len(rec.entries))
					}
					for _, row := range rec.entries {
						if !strings.HasPrefix(row.id, fmt.Sprintf("%d-", i)) {
							t.Fatal("cross-instance leak")
						}
					}
				}
				return
			}
			if test == "retry" || test == "retryError" {
				op = "retry"
				url += "/retry"
			}
			body := `{"id":"` + id + `"}`
			if test == "malformed" {
				body = "{"
			}
			if test == "duplicate" || test == "cross" {
				code, out, _ := call(a, ctx, "POST", path, body)
				if code != 200 || !out.Changed || len(p.entries) != 3 {
					t.Fatal("seed failed")
				}
				p.entries = nil
				change = false
			}
			var out core.Result
			if strings.HasPrefix(test, "consume") || test == "cross" {
				if a.Consume == nil {
					t.Fatal("missing consumer")
				}
				var got error
				out, got = a.Consume(ctx, core.Input{ID: id})
				if !errors.Is(got, e) {
					t.Fatalf("error %v want %v", got, e)
				}
			} else {
				var code int
				var raw string
				code, out, raw = call(a, ctx, method, url, body)
				if code != status && !(status == 404 && code == 405) {
					t.Fatalf("status %d want %d body %q", code, status, raw)
				}
			}
			if status == 200 && out != (core.Result{ID: id, Changed: change, Operation: op}) {
				t.Fatal("unexpected output", out)
			}
			var want []logEntry
			if doSave {
				want = append(want, logEntry{"save", op, id, test, nil})
			}
			if change {
				want = append(want, logEntry{"change", op, id, test, nil})
			}
			if audit {
				want = append(want, logEntry{"audit", op, id, test, e})
			}
			if len(p.entries) != len(want) {
				t.Fatalf("entries %v want %v", p.entries, want)
			}
			for i, row := range want {
				if p.entries[i] != row {
					t.Fatalf("%v want %v", p.entries, want)
				}
			}
		})
	}
}
