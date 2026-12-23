package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
)

type change struct {
	Stopped bool
	Value   string
}
type marker interface{ Mark() }

func (*change) Mark() {}

type key struct{}
type rec = map[string]any

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func version() rec {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		panic("missing Go build information")
	}
	for _, m := range info.Deps {
		if m.Path == "go.laravel.com" && m.Replace == nil {
			return rec{"go": runtime.Version(), "module": m.Path, "version": m.Version, "sum": m.Sum}
		}
	}
	panic("Laravel Go module not found")
}

func main() {
	ctx := context.WithValue(context.Background(), key{}, "request-17")
	out := rec{"runtime": version()}
	trace := []string{}
	log := func(s string) { trace = append(trace, s) }
	take := func() []string { t := trace; trace = []string{}; return t }
	a := event.Listen(func(context.Context, *change) error { log("A"); return nil })
	b := event.Listen(func(context.Context, *change) error { log("B"); return nil })
	i := event.Listen(func(context.Context, marker) error { log("I"); return nil })
	dispatch := func(e *change, list ...event.Listener) error { return event.New(list).Dispatch(ctx, e) }
	must(dispatch(&change{}))
	out["empty"] = take()
	must(dispatch(&change{}, a, i, b))
	out["equal_order"] = take()
	must(dispatch(&change{}, a, a, b))
	out["duplicate"] = take()
	must(dispatch(&change{}, a, b, i))
	out["interface_last"] = take()
	must(event.New([]event.Listener{a, i, b}).Dispatch(ctx, change{}))
	out["value_not_pointer"] = take()
	stop := event.Listen(func(c context.Context, e *change) error { log("A"); e.Stopped = true; return nil })
	must(dispatch(&change{}, stop, b))
	out["stop_field"] = take()
	must(dispatch(&change{Stopped: true}, a, b))
	out["pre_stopped_field"] = take()
	edit := event.Listen(func(c context.Context, e *change) error { log("A"); e.Value = "changed"; return nil })
	observe := event.Listen(func(c context.Context, e *change) error { log(e.Value); return nil })
	e := &change{}
	must(dispatch(e, edit, observe))
	out["mutation"] = rec{"trace": take(), "value": e.Value}
	first := errors.New("listener-A")
	second := errors.New("listener-B")
	failA := event.Listen(func(context.Context, *change) error { log("A"); return first })
	failB := event.Listen(func(context.Context, *change) error { log("B"); return second })
	err := dispatch(&change{}, failA, b)
	out["fail_fast"] = rec{"trace": take(), "matched": errors.Is(err, first)}
	err = dispatch(&change{}, failA.ContinueOnError(), failB.ContinueOnError(), i)
	out["join_errors"] = rec{"trace": take(), "first": errors.Is(err, first), "second": errors.Is(err, second)}
	listeners := []event.Listener{a}
	old := event.New(listeners)
	listeners[0] = b
	must(old.Dispatch(ctx, e))
	before := take()
	listeners = append(listeners, i)
	must(old.Dispatch(ctx, e))
	after := take()
	must(event.New(listeners).Dispatch(ctx, e))
	out["registry"] = rec{"input_replaced": before, "input_appended": after, "rebuilt": take()}
	capture := event.Listen(func(c context.Context, e *change) error {
		log(fmt.Sprint(c.Value(key{})))
		log(fmt.Sprint(c.Err()))
		return nil
	})
	c, cancel := context.WithCancel(ctx)
	cancel()
	must(event.New([]event.Listener{capture}).Dispatch(c, e))
	out["cancelled"] = take()
	must(event.New([]event.Listener{capture}).Dispatch(event.Muted(ctx), e))
	out["muted"] = take()
	for _, mode := range []string{"commit", "rollback", "fail_now", "fail_deferred", "outer_ctx", "pointer_mutation"} {
		out["tx_"+mode] = probeTx(ctx, mode)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	must(enc.Encode(out))
}

func probeTx(ctx context.Context, mode string) rec {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	conn, err := db.Open(db.Config{URL: "sqlite::memory:", Logger: logger}, sqlite.Driver)
	must(err)
	defer conn.Close()
	ctx = conn.Context(ctx)
	_, err = conn.Exec(ctx, "CREATE TABLE entries (id INTEGER)")
	must(err)
	trace := []string{}
	record := func(c context.Context, s string) {
		trace = append(trace, fmt.Sprintf("%s:tx=%t:%v", s, db.InTransaction(c), c.Value(key{})))
	}
	failure := errors.New("probe-listener-failure")
	rollback := errors.New("explicit-rollback")
	d := event.New([]event.Listener{
		event.Listen(func(c context.Context, e *change) error {
			record(c, "ordinary")
			if mode == "pointer_mutation" {
				trace = append(trace, e.Value)
			}
			if mode == "fail_deferred" {
				return failure
			}
			return nil
		}),
		event.ListenAtDispatch(func(c context.Context, e *change) error {
			record(c, "now")
			if mode == "pointer_mutation" {
				trace = append(trace, e.Value)
			}
			if mode == "fail_now" {
				return failure
			}
			return nil
		}),
	})
	var dispatchErr error
	txErr := db.Transaction(ctx, func(tx context.Context) error {
		if _, err := db.From(tx).Exec(tx, "INSERT INTO entries VALUES (1)"); err != nil {
			return err
		}
		pass := tx
		if mode == "outer_ctx" {
			pass = ctx
		}
		payload := &change{Value: "before"}
		dispatchErr = d.Dispatch(pass, payload)
		payload.Value = "after"
		trace = append(trace, "dispatch_return")
		if dispatchErr != nil {
			return dispatchErr
		}
		if mode == "rollback" || mode == "outer_ctx" {
			return rollback
		}
		return nil
	})
	trace = append(trace, "tx_return")
	if txErr != nil && !errors.Is(txErr, rollback) && !errors.Is(txErr, failure) {
		panic(txErr)
	}
	var count int
	must(conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM entries").Scan(&count))
	return rec{"trace": trace, "rows": count, "dispatch_error": fmt.Sprint(dispatchErr), "transaction_error": fmt.Sprint(txErr), "failure_logged": strings.Contains(logs.String(), failure.Error())}
}
