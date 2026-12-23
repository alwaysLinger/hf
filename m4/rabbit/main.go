// Loopback-only ABI probe for a fresh, disposable RabbitMQ.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	mainQ = "hf4.main"
	deadQ = "hf4.dead"
	topic = "hf4.topic"
	dlx   = "hf4.dlx"
	key   = "order.changed"
)

type M = map[string]any
type Change struct {
	V       int             `json:"v"`
	EventID string          `json:"event_id"`
	Type    string          `json:"type"`
	OrderID string          `json:"order_id"`
	Version int             `json:"version"`
	Tenant  string          `json:"tenant"`
	Amount  string          `json:"amount"`
	Note    *string         `json:"note"`
	Extra   json.RawMessage `json:"extra,omitempty"`
}

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func emit(m M) { must(json.NewEncoder(os.Stdout).Encode(m)) }
func main() {
	pw := os.Getenv("M4_RABBIT_PASSWORD")
	if len(pw) != 36 {
		panic("isolated broker required")
	}
	conn, e := amqp.DialConfig("amqp://127.0.0.1:15672/", amqp.Config{SASL: []amqp.Authentication{&amqp.PlainAuth{Username: "hf4", Password: pw}}})
	must(e)
	defer conn.Close()
	ch, e := conn.Channel()
	must(e)
	defer ch.Close()
	cmd, mode := os.Args[1], os.Args[2]
	switch cmd {
	case "init":
		must(ch.ExchangeDeclare(topic, "topic", true, false, false, false, nil))
		must(ch.ExchangeDeclare(dlx, "direct", true, false, false, false, nil))
		_, e = ch.QueueDeclare(deadQ, true, false, false, false, nil)
		must(e)
		must(ch.QueueBind(deadQ, "dead", dlx, false, nil))
		_, e = ch.QueueDeclare(mainQ, true, false, false, false, amqp.Table{"x-dead-letter-exchange": dlx, "x-dead-letter-routing-key": "dead"})
		must(e)
		must(ch.QueueBind(mainQ, key, topic, false, nil))
		emit(M{"broker": conn.Properties["product"], "version": conn.Properties["version"], "exchange": topic, "queue": mainQ, "dlq": deadQ})
	case "status":
		m, e := ch.QueueInspect(mainQ)
		must(e)
		d, e := ch.QueueInspect(deadQ)
		must(e)
		emit(M{"ready": m.Messages, "dead": d.Messages, "consumers": m.Consumers})
	case "publish":
		in, e := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		must(e)
		var v Change
		must(json.Unmarshal(in, &v))
		if v.V != 1 || v.EventID == "" || v.OrderID == "" || v.Type != "order.changed" {
			panic("event contract")
		}
		body, e := json.Marshal(v)
		must(e)
		routing := key
		if mode == "unrouted" {
			routing = "missing"
		}
		returned := ch.NotifyReturn(make(chan amqp.Return, 1))
		must(ch.Confirm(false))
		confirm := ch.NotifyPublish(make(chan amqp.Confirmation, 1))
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		must(ch.PublishWithContext(c, topic, routing, true, false, amqp.Publishing{DeliveryMode: amqp.Persistent, ContentType: "application/json", MessageId: v.EventID, Body: body}))
		select {
		case a, ok := <-confirm:
			if !ok {
				panic("publisher closed")
			}
			m := M{"producer": "go", "confirmed": a.Ack, "raw": string(body), "routing_key": routing, "mandatory": true, "returned": nil}
			select {
			case r := <-returned:
				m["returned"] = M{"code": r.ReplyCode, "text": r.ReplyText, "message_id": r.MessageId}
			default:
			}
			emit(m)
		case <-c.Done():
			panic(c.Err())
		}
	case "consume", "dlq":
		q := mainQ
		if cmd == "dlq" {
			q = deadQ
		}
		until := time.Now().Add(6 * time.Second)
		for {
			msg, ok, e := ch.Get(q, false)
			must(e)
			if !ok {
				if time.Now().After(until) {
					panic("empty queue")
				}
				time.Sleep(25 * time.Millisecond)
				continue
			}
			var v Change
			must(json.Unmarshal(msg.Body, &v))
			m := M{"consumer": "go", "disposition": mode, "event": v, "redelivered": msg.Redelivered, "content_type": msg.ContentType, "delivery_mode": msg.DeliveryMode, "raw": string(msg.Body)}
			if cmd == "dlq" {
				m["reason"] = msg.Headers["x-first-death-reason"]
				m["from"] = msg.Headers["x-first-death-queue"]
			}
			switch mode {
			case "gate":
				emit(m)
				for i := 0; i <= 800; i++ {
					if _, err := os.Stat(os.Getenv("M4_ACK_FILE")); err == nil {
						must(msg.Ack(false))
						return
					}
					if i == 800 {
						panic("missing application commit")
					}
					time.Sleep(20 * time.Millisecond)
				}

			case "ack":
				must(msg.Ack(false))
			case "requeue":
				must(msg.Nack(false, true))
			case "drop":
				must(msg.Reject(false))
			case "hold":
				emit(m)
				time.Sleep(30 * time.Second)
				panic("child not killed")
			default:
				panic("bad disposition")
			}
			emit(m)
			break
		}
	default:
		panic(fmt.Errorf("unknown action %q", cmd))
	}
}
