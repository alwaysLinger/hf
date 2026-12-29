package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"example.org/hello/wired"
	"github.com/hyperf/hf/hftest"
)

func TestPreviewEdit(t *testing.T) {
	c := hftest.New(t, wired.Build)
	for _, change := range []map[string]any{
		{},
		{"enabled": false, "quota": json.Number("0")},
		{"remark": nil},
		{"remark": ""},
	} {
		rec, err := c.JSON(t.Context(), "PATCH", "/products/preview", change)
		if err != nil {
			t.Fatal(err)
		}
		hftest.AssertStatus(t, rec, 200)
		got, err := hftest.DecodeJSON[map[string]any](rec)
		if err != nil || !reflect.DeepEqual(got, change) {
			t.Fatalf("changes = %#v, want %#v, error = %v", got, change, err)
		}
	}
	rec, err := c.JSON(t.Context(), "PATCH", "/products/preview", map[string]string{
		"remark": strings.Repeat("茶", 501),
	})
	if err != nil {
		t.Fatal(err)
	}
	hftest.AssertFieldError(t, rec, "remark", "length")
}
