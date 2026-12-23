package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/nats-io/nats.go"
	"os"
	"strconv"
	"time"
)

const wait = 5 * time.Second

type M = map[string]any

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func emit(m M) { must(json.NewEncoder(os.Stdout).Encode(m)) }
func main() {
	op, subject, arg := os.Args[1], os.Args[2], os.Args[3]
	c, e := nats.Connect("nats://127.0.0.1:14222", nats.NoReconnect(), nats.Timeout(wait))
	must(e)
	defer c.Close()
	body := func() []byte {
		var obj map[string]any
		must(json.Unmarshal([]byte(arg), &obj))
		b, e := json.Marshal(obj)
		must(e)
		return b
	}
	js, e := c.JetStream(nats.MaxWait(wait))
	must(e)
	switch op {
	case "batch":
		for i := 0; i < 32; i++ {
			must(c.Publish(subject, []byte(strconv.Itoa(i))))
		}
		must(c.Publish(subject+".end", []byte("done")))
		must(c.FlushTimeout(wait))
		emit(M{"sent": 32})
	case "pub":
		data := body()
		must(c.Publish(subject, data))
		must(c.FlushTimeout(wait))
		emit(M{"raw": string(data)})
	case "request":
		m, e := c.Request(subject, []byte(arg), wait)
		must(e)
		emit(M{"reply": string(m.Data)})
	case "sub", "echo", "pausecore":
		sub, e := c.SubscribeSync(subject)
		must(e)
		must(c.FlushTimeout(wait))
		emit(M{"ready": true})
		qty, e := strconv.Atoi(arg)
		must(e)
		var items []M
		for range qty {
			m, e := sub.NextMsg(wait)
			must(e)
			if op == "pausecore" {
				emit(M{"raw": string(m.Data)})
				time.Sleep(time.Second * 20)
				panic("kill timeout")
			}
			if op == "echo" {
				must(m.Respond(m.Data))
				must(c.FlushTimeout(wait))
			}
			items = append(items, M{"raw": string(m.Data)})
		}
		emit(M{"seen": items})
	case "init":
		_, e = js.AddStream(&nats.StreamConfig{Name: "M4", Subjects: []string{"m4.durable.*"}, Storage: nats.FileStorage, Replicas: 1, Duplicates: time.Minute})
		must(e)
		for _, name := range []string{"php", "go", "restart"} {
			_, e = js.AddConsumer("M4", &nats.ConsumerConfig{Durable: name, AckPolicy: nats.AckExplicitPolicy, AckWait: 1200 * time.Millisecond, FilterSubject: "m4.durable." + name, MaxDeliver: 4})
			must(e)
		}
		emit(M{"storage": "file", "replicas": 1, "ack_ms": 1200, "max_deliver": 4, "duplicate_s": 60})
	case "jspub", "dedup":
		var opts []nats.PubOpt
		if op == "dedup" {
			opts = append(opts, nats.MsgId("m4-event-duplicate"))
		}
		data := body()
		ack, e := js.Publish(subject, data, opts...)
		must(e)
		emit(M{"raw": string(data), "seq": ack.Sequence, "duplicate": ack.Duplicate})
	case "pull", "pause":
		sub, e := js.PullSubscribe("m4.durable."+subject, subject, nats.Bind("M4", subject))
		must(e)
		ms, e := sub.Fetch(1, nats.MaxWait(wait))
		must(e)
		m := ms[0]
		md, e := m.Metadata()
		must(e)
		seen := M{"raw": string(m.Data), "delivered": md.NumDelivered, "seq": md.Sequence.Stream}
		if op == "pause" {
			emit(seen)
			time.Sleep(20 * time.Second)
			panic("kill timeout")
		}
		must(m.AckSync(nats.AckWait(wait)))
		emit(seen)
	case "state":
		state, e := js.ConsumerInfo("M4", subject)
		must(e)
		emit(M{"ack_pending": state.NumAckPending, "pending": state.NumPending, "ack_floor": state.AckFloor.Stream})
	case "queue":
		// Barrier after every batch prevents publishing before both subscriptions exist.
		s, e := c.QueueSubscribeSync(subject, "order_workers")
		must(e)
		must(c.FlushTimeout(wait))
		emit(M{"ready": true})
		var seen []M
		for {
			m, e := s.NextMsg(2 * time.Second)
			if errors.Is(e, nats.ErrTimeout) {
				break
			}
			must(e)
			seen = append(seen, M{"raw": string(m.Data)})
		}
		emit(M{"seen": seen})
	default:
		panic(fmt.Sprint("unsupported operation ", op))
	}
}
