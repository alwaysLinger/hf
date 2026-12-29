package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.org/hello/wired"
)

func TestGreeting(t *testing.T) {
	t.Setenv("HF_CFG__SERVICES__GREETING__PREFIX", "shop")
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})

	got, err := app.Call(t.Context(), "service greeting", "Lin")
	if err != nil || got != "command:shop:Lin" {
		t.Fatalf("command = %q, error = %v", got, err)
	}

	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"text":"Lin"}`, http.StatusOK},
		{`{"text":" "}`, http.StatusUnprocessableEntity},
	} {
		req := httptest.NewRequest(http.MethodPost, "/services/greeting", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.HTTP.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		if tc.code == http.StatusOK {
			var result struct{ Value string }
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Value != "http:shop:Lin" {
				t.Fatalf("response = %s, error = %v", rec.Body, err)
			}
		}
	}
}
