package main

import (
	"net/http/httptest"
	"slices"
	"testing"

	"example.org/demo/wired"
	"github.com/hyperf/hf/hftest"
)

func TestRegistration(t *testing.T) {
	c := hftest.New(t, wired.Build)
	res := c.Do(httptest.NewRequestWithContext(t.Context(), "GET", "/demo/42", nil))
	if res.Code != 200 || res.Body.String() != "demo:42" || !slices.Equal(res.Header().Values("Layer"), []string{"inner", "outer"}) {
		t.Fatal(res.Code, res.Body, res.Header())
	}
	if got, err := c.Call(t.Context(), "demo ping"); err != nil || got != "1" {
		t.Fatalf("listener calls=%q, err=%v", got, err)
	}
}
