package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hyperf/hf/interop/orderqueue"
	"github.com/hyperf/hf/interop/orderstore"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func send(x any) { check(json.NewEncoder(os.Stdout).Encode(x)) }
func arg(n int) string {
	if len(os.Args) <= n {
		return ""
	}
	return os.Args[n]
}
func main() {
	db, close, e := orderstore.Open()
	check(e)
	defer close()
	r, done, e := orderstore.Cache()
	check(e)
	defer done()
	q := orderqueue.Queue{DB: db, R: r}
	c, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	checkpoint := func(step string) {
		if step == os.Getenv("M4_PAUSE") {
			send(map[string]string{"checkpoint": step})
			select {
			case <-c.Done():
			case <-time.After(10 * time.Second):
				panic("controller timeout")
			}
		}
	}
	switch cmd := arg(1); cmd {
	case "apply":
		var raw json.RawMessage
		check(json.NewDecoder(os.Stdin).Decode(&raw))
		v, e := orderqueue.Decode(string(raw))
		check(e)
		result, e := q.Apply(c, v, checkpoint)
		check(e)
		send(result)

	case "relay", "repair":
		st, e := q.Relay(c, arg(2), cmd == "repair", checkpoint)
		check(e)
		send(st)
	case "one":
		s, e := q.Consume(c, arg(2) == "fail", checkpoint)
		check(e)
		send(s)
	case "work":
		count := 0
		for c.Err() == nil {
			s, e := q.Consume(c, false, checkpoint)
			if e != nil && c.Err() != nil {
				break
			}
			check(e)
			if s == "empty" {
				select {
				case <-c.Done():
				case <-time.After(40 * time.Millisecond):
				}
				continue
			}
			count++
			send(s)
		}
		send(map[string]any{"stopped": true, "processed": count})
	case "tick":
		x, e := q.Tick(c)
		check(e)
		send(x)
	case "reload":
		n, e := q.Reload(c, arg(2))
		check(e)
		send(n)
	case "reserve":
		raw, e := q.Reserve(c, 3)
		check(e)
		send(raw)
	case "ack":
		var raw string
		check(json.NewDecoder(os.Stdin).Decode(&raw))
		e = q.Ack(c, raw)
		if e == orderqueue.ErrLease {
			send("rejected")
		} else {
			check(e)
			send("acked")
		}
	default:
		panic(fmt.Sprint("unknown command: ", cmd))
	}
}
