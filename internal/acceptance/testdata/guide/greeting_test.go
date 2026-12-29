package main

import (
	"net/http"
	"testing"

	"example.org/hello/wired"
	"github.com/hyperf/hf/hftest"
)

func TestGreeting(t *testing.T) {
	t.Setenv("HF_CFG__SERVICES__GREETING__PREFIX", "shop")
	c := hftest.New(t, wired.Build)
	got, err := c.Call(t.Context(), "service greeting", "Lin")
	if err != nil || got != "command:shop:Lin" {
		t.Fatalf("command = %q, error = %v", got, err)
	}

	for _, tc := range []struct {
		text string
		code int
	}{
		{"Lin", http.StatusOK},
		{" ", http.StatusUnprocessableEntity},
	} {
		rec, err := c.JSON(t.Context(), http.MethodPost, "/services/greeting", map[string]string{"text": tc.text})
		if err != nil {
			t.Fatal(err)
		}
		hftest.AssertStatus(t, rec, tc.code)
		if tc.code == http.StatusOK {
			result, err := hftest.DecodeJSON[struct{ Value string }](rec)
			if err != nil || result.Value != "http:shop:Lin" {
				t.Fatalf("response = %q, error = %v", result.Value, err)
			}
		}
	}
}
