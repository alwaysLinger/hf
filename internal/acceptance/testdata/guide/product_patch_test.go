package request_product

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hyperf/hf/validation"
)

func TestProductPatch(t *testing.T) {
	request := func() *http.Request {
		r := httptest.NewRequest("PATCH", "/products/42", strings.NewReader(`{"enabled":false,"remark":null}`))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	if _, err := Bind(request(), nil); !errors.Is(err, validation.ErrUnauthorized) {
		t.Fatalf("missing policy: %v", err)
	}
	input, err := Bind(request(), validation.Allow)
	if err != nil {
		t.Fatal(err)
	}
	enabled, set := input.Enabled.Get()
	_, quotaSet := input.Quota.Get()
	remark, clear := input.Remark.Get()
	if !set || enabled || quotaSet || !clear || remark != nil {
		t.Fatal("expected false, omitted quota and explicit null")
	}
}
