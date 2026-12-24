package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/validation"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONExceptions(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	special := errors.New("intercepted")
	route := Route{Method: "POST", Pattern: "/items/{id}", Handle: func(r *http.Request) (Response, error) {
		switch r.PathValue("id") {
		case "denied":
			return Response{}, fmt.Errorf("private value: %w", validation.ErrUnauthorized)
		case "error":
			return Response{}, errors.New("private SQL")
		case "panic":
			panic("private panic")
		case "timeout":
			return Response{}, context.DeadlineExceeded
		case "special":
			return Response{}, special
		case "broken":
			return JSON(200, make(chan int))
		}
		type Input struct {
			Name string `json:"name"`
		}
		in, err := BindJSON(r, 40, validation.FormRequest[Input]{Authorize: validation.Allow, Fields: []validation.Field{{Path: "name", Rules: []validation.Rule{validation.Required(), validation.Length(2, 10)}}}})
		if err != nil {
			return Response{}, err
		}
		return JSON(201, in)
	}}
	app := mustServer(t, Options{Events: event.New(), Routes: []Route{route}, MaxJSONBytes: 64, Exceptions: ExceptionChain{
		func(_ *http.Request, err error) (Response, bool) {
			return Text(418, "handled"), errors.Is(err, special)
		}, JSONExceptions(log),
	}})
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/items/1", `{"name":"深圳"}`, 201}, {"POST", "/items/1", `{"name":"x"}`, 422}, {"POST", "/items/1", `{"name":"private","extra":1}`, 400},
		{"POST", "/items/1", "{", 400}, {"POST", "/items/1", strings.Repeat(" ", 43) + "{}", 413}, {"POST", "/items/1", strings.Repeat(" ", 66) + "{}", 413},
		{"POST", "/items/denied", "{}", 403}, {"POST", "/items/timeout", "{}", 408}, {"POST", "/items/error", "{}", 500}, {"POST", "/items/panic", "{}", 500},
		{"POST", "/items/broken", "{}", 500}, {"POST", "/items/special", "{}", 418}, {"GET", "/items/42", "", 405}, {"GET", "/missing", "", 404},
	} {
		req := httptest.NewRequest(tc.method, tc.path+"?name=private", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != tc.status || strings.Contains(rec.Body.String(), "private") {
			t.Fatalf("%v got %d %s", tc, rec.Code, rec.Body.String())
		}
		if tc.status == 418 && rec.Body.String() == "handled" {
			continue
		}
		if rec.Header().Get("Content-Type") != "application/json" {
			t.Fatal(tc)
		}
		if tc.status == 201 && rec.Body.String() == tc.body {
			continue
		}
		var p Problem
		if json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Status != tc.status || p.Message != http.StatusText(tc.status) {
			t.Fatal(tc, p)
		}
		if tc.status == 422 && strings.Join(p.Errors["name"], ",") != "length" {
			t.Fatal(p)
		}
		if tc.status == 405 && rec.Header().Get("Allow") != "POST" {
			t.Fatal("no Allow")
		}
	}
	if strings.Contains(logs.String(), "private") || strings.Count(logs.String(), "request failed") != 3 {
		t.Fatal(logs.String())
	}
	for _, status := range []int{199, 204, 205, 304, 600} {
		if _, err := JSON(status, nil); err == nil {
			t.Fatal("unexpected JSON status", status)
		}
	}
}
