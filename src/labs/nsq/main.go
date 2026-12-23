package main

import (
	"encoding/json"
	"fmt"
	nsq "github.com/nsqio/go-nsq"
	"io"
	"log"
	"os"
	"time"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func send(v any) { check(json.NewEncoder(os.Stdout).Encode(v)) }

type sample struct {
	ID       string `json:"id"`
	Attempts uint16 `json:"attempts"`
	Raw      string `json:"raw"`
}

func main() {
	mode, t, arg := os.Args[1], os.Args[2], os.Args[3]
	cfg := nsq.NewConfig()
	cfg.MaxInFlight = 1
	cfg.MaxAttempts = 4
	cfg.OutputBufferTimeout = 25 * time.Millisecond
	addr := "127.0.0.1:14150"
	quiet := log.New(io.Discard, "", 0)
	if mode == "pub" {
		p, e := nsq.NewProducer(addr, cfg)
		check(e)
		p.SetLogger(quiet, nsq.LogLevelError)
		defer p.Stop()
		var event map[string]any
		check(json.Unmarshal([]byte(arg), &event))
		body, e := json.Marshal(event)
		check(e)
		check(p.Publish(t, body))
		send(map[string]any{"confirmed": true, "raw": string(body)})
		return
	}
	c, e := nsq.NewConsumer(t, arg, cfg)
	check(e)
	c.SetLogger(quiet, nsq.LogLevelError)
	rows := []sample{}
	c.AddHandler(nsq.HandlerFunc(func(m *nsq.Message) error {
		m.DisableAutoResponse()
		r := sample{string(m.ID[:]), m.Attempts, string(m.Body)}
		rows = append(rows, r)
		if mode == "pause" {
			send(r)
			time.Sleep(20 * time.Second)
			panic("pause timeout")
		}
		if mode == "retry" && len(rows) == 1 {
			m.RequeueWithoutBackoff(10 * time.Millisecond)
			return nil
		}
		if mode == "pair" && len(rows) == 1 {
			m.Finish()
			return nil
		}
		m.Finish()
		c.Stop()
		return nil
	}))
	check(c.ConnectToNSQD(addr))
	select {
	case <-c.StopChan:
	case <-time.After(12 * time.Second):
		panic(fmt.Sprint("message timeout ", t))
	}
	send(map[string]any{"events": rows})
}
