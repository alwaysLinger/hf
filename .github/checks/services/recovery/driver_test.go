package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMissDoesNotExtendNextPhase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests, polls int
		transport := roundTrip(func(r *http.Request) (*http.Response, error) {
			code, body := http.StatusNoContent, ""
			switch r.URL.Path {
			case "/_counts":
				polls++
				code, body = 200, `{"Sent":1}`
			case "/_sample":
			case "/catalog/999/req00002":
				requests++
				code, body = 200, `{"ID":"req00002","Class":"ok"}`
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		defer func(prev http.RoundTripper) { admin.Transport = prev }(admin.Transport)
		admin.Transport = transport
		var records bytes.Buffer
		p := &process{URL: "http://127.0.0.1"}
		x := exerciseRun{front: p, peer: p, client: &http.Client{Transport: transport}, seq: 1,
			samples: &journal{enc: json.NewEncoder(&records)}, phases: &journal{enc: json.NewEncoder(io.Discard)}}
		x.send("blocked", 1, time.Now().Add(-150*time.Millisecond), time.Now())
		start := time.Now()
		x.phase("next", "", 1, time.Time{})
		if requests != 1 || polls != 1 || time.Since(start) != 40*time.Millisecond {
			t.Errorf("sent %d, polled %d times, phase took %v", requests, polls, time.Since(start))
		}
		dec := json.NewDecoder(&records)
		var miss, sent point
		if dec.Decode(&miss) != nil || dec.Decode(&sent) != nil || miss.Error != "slot missed" || sent.Body.ID != "req00002" {
			t.Error("lost or replayed a planned request", miss, sent)
		}
	})
}
