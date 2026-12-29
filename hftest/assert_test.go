package hftest

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/hyperf/hf/web"
)

func recordedResponse(status int, body string) *httptest.ResponseRecorder {
	r := httptest.NewRecorder()
	r.WriteHeader(status)
	r.WriteString(body)
	return r
}

func TestResponseAssertions(t *testing.T) {
	const body = `{"status":422,"message":"invalid","errors":{"items.0.qty":["required","min"]}}`
	r := recordedResponse(422, body)
	AssertStatus(t, r, 422)
	AssertFieldError(t, r, "items.0.qty", "min")
	p, err := DecodeJSON[web.Problem](r)
	if err != nil || p.Message != "invalid" || r.Body.String() != body {
		t.Fatal("assertions must leave the original response readable")
	}
	m, err := DecodeJSON[map[string]any](recordedResponse(200, `{"id":9007199254740993}`))
	if err != nil || m["id"] != json.Number("9007199254740993") {
		t.Fatal("dynamic numbers must keep their precision")
	}
	for _, invalid := range []*httptest.ResponseRecorder{
		nil, {}, recordedResponse(422, ""), recordedResponse(422, body+" {}"),
		recordedResponse(422, `{"extra":true}`), recordedResponse(422, "{\"message\":\"\xff\"}"),
	} {
		if _, err := DecodeJSON[web.Problem](invalid); err == nil {
			t.Error("accepted invalid response")
		}
	}
}

func TestResponseAssertionFailures(t *testing.T) {
	const body = `{"status":422,"message":"secret-input","errors":{"items.0.qty":["min"]}}`
	assertionFailures(t, map[string]func(*testing.T){
		"status": func(t *testing.T) { AssertStatus(t, recordedResponse(422, body), 201) },
		"nil":    func(t *testing.T) { AssertStatus(t, nil, 200) },
		"http":   func(t *testing.T) { AssertFieldError(t, recordedResponse(400, body), "items.0.qty", "min") },
		"problem": func(t *testing.T) {
			AssertFieldError(t, recordedResponse(422, strings.Replace(body, "422", "400", 1)), "items.0.qty", "min")
		},
		"text":   func(t *testing.T) { AssertFieldError(t, recordedResponse(422, "secret-input"), "qty", "min") },
		"decode": func(t *testing.T) { AssertFieldError(t, recordedResponse(422, `{"secret-input":1}`), "qty", "min") },
		"field":  func(t *testing.T) { AssertFieldError(t, recordedResponse(422, body), "qty", "min") },
		"rule":   func(t *testing.T) { AssertFieldError(t, recordedResponse(422, body), "items.0.qty", "mi") },
	})
}

// Exercise real testing.T failures without marking the parent test as failed.
func assertionFailures(t *testing.T, cases map[string]func(*testing.T)) {
	t.Helper()
	const key = "HFTEST_ASSERT_CHILD"
	if os.Getenv(key) == t.Name() {
		for name, run := range cases {
			t.Run(name, run)
		}
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), key+"="+t.Name())
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	log := string(output)
	if strings.Contains(log, "secret-input") {
		t.Fatal("assertion leaked sensitive input")
	}
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || strings.Contains(log, "panic:") ||
		strings.Contains(log, "assert.go:") || strings.Contains(log, "database.go:") {
		t.Fatalf("expected failures at the assertion call sites: %v\n%s", err, log)
	}
	for name := range cases {
		if !strings.Contains(log, "--- FAIL: "+t.Name()+"/"+name+" ") {
			t.Errorf("missing failure for %s\n%s", name, log)
		}
	}
}
