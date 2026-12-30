package main

import (
	"net/http"
	"net/http/httptrace"
	"time"
)

type wirePoint struct {
	ID, Trace, Event string
	At, Deadline     int64
}

func traceRequest(r *http.Request, dst *journal) *http.Request {
	id, trace := r.Header.Get("X-Request-ID"), r.Header.Get("Traceparent")
	deadline, ok := r.Context().Deadline()
	var until int64
	if ok {
		until = deadline.UnixNano()
	}
	log := func(e string) { dst.put(wirePoint{id, trace, e, time.Now().UnixNano(), until}) }
	hooks := &httptrace.ClientTrace{
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			if i.Err == nil {
				log("write")
			} else {
				log("write-error")
			}
		},
		GotFirstResponseByte: func() { log("first-byte") },
	}
	return r.WithContext(httptrace.WithClientTrace(r.Context(), hooks))
}

type monitored struct {
	base http.RoundTripper
	dst  *journal
}

func (m monitored) RoundTrip(r *http.Request) (*http.Response, error) {
	id, trace := r.Header.Get("X-Request-ID"), r.Header.Get("Traceparent")
	deadline, _ := r.Context().Deadline()
	at := time.Now().UnixNano()
	res, err := m.base.RoundTrip(traceRequest(r, m.dst))
	end := time.Now().UnixNano()
	result := "headers"
	if err != nil {
		result = "error"
	}
	if r.Context().Err() != nil {
		result += " context-done"
	}
	m.dst.put(wirePoint{id, trace, "begin", at, deadline.UnixNano()})
	m.dst.put(wirePoint{id, trace, result, end, deadline.UnixNano()})
	return res, err
}
