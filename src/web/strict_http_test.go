package web

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/validation"
)

// Keep the form fields as text. A typed int field would convert "7" before
// the rule runs and would test a different contract.
type strictForm struct {
	X  string `bind:"form,x,optional" json:"x"`
	Y  string `bind:"form,y,optional" json:"y"`
	ID string `bind:"form,id,optional" json:"id"`
}

func TestM21HTTPValidation(t *testing.T) {
	cases := []struct {
		name, document, form, phpRule, code, phpFailure string
		rule                                            validation.Rule
	}{
		{"integer", `{"x":"7"}`, "x=7", "integer", "integer", "", validation.Integer()},
		{"boolean", `{"x":1}`, "x=1", "boolean", "boolean", "", validation.Boolean()},
		{"condition", `{"id":"1"}`, "id=1", "required_if:id,1", "", "x:required_if", validation.RequiredIf("id", 1)},
		{"null", `{"x":null}`, "x=", "same:y", "same", "", validation.Same("y")},
		{"spaces", `{"x":"  ","y":"a"}`, "x=++&y=a", "same:y", "same", "", validation.Same("y")},
	}
	var reference []map[string]any
	var expected []string
	for _, tc := range cases {
		fields := []validation.Field{{Path: "x", Rules: []validation.Rule{tc.rule}}}
		var calls atomic.Int32
		handle := func(r *http.Request) (Response, error) {
			var err error
			switch r.Pattern {
			case "/form":
				_, err = Bind(r, 256, validation.FormRequest[strictForm]{Authorize: validation.Allow, Fields: fields})
			case "/json":
				_, err = BindJSON(r, 256, validation.FormRequest[map[string]any]{Authorize: validation.Allow, Fields: fields})
			default:
				return Text(500, "unexpected route"), nil
			}
			if err != nil {
				return Response{}, err
			}
			calls.Add(1)
			return Text(200, "accepted"), nil
		}
		app := mustServer(t, Options{
			Events: event.New(), Exceptions: ExceptionChain{JSONExceptions(nil)}, MaxJSONBytes: 256,
			Routes: []Route{{"POST", "/json", handle, nil}, {"POST", "/form", handle, nil}},
		})
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(app)
			defer s.Close()
			client := s.Client()
			client.Timeout = 5 * time.Second
			for _, input := range []struct{ path, media, body string }{
				{"/json", "application/json", tc.document},
				{"/form", "application/x-www-form-urlencoded", tc.form},
			} {
				before := calls.Load()
				res, err := client.Post(s.URL+input.path, input.media, strings.NewReader(input.body))
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				n := calls.Load() - before
				if tc.code == "" {
					if res.StatusCode != 200 || string(body) != "accepted" || n != 1 {
						t.Fatalf("%s status=%d calls=%d body=%s", input.path, res.StatusCode, n, body)
					}
				} else {
					var problem Problem
					want := map[string][]string{"x": {tc.code}}
					if res.StatusCode != 422 || n != 0 || json.Unmarshal(body, &problem) != nil ||
						problem.Status != 422 || !reflect.DeepEqual(problem.Errors, want) {
						t.Fatalf("%s status=%d calls=%d body=%s", input.path, res.StatusCode, n, body)
					}
				}
				t.Logf("%s status=%d code=%q calls=%d", input.path, res.StatusCode, tc.code, n)
			}
		})
		reference = append(reference,
			map[string]any{"input": json.RawMessage(tc.document), "path": "x", "rule": tc.phpRule},
			map[string]any{"form": tc.form, "path": "x", "rule": tc.phpRule})
		expected = append(expected, tc.phpFailure, tc.phpFailure)
	}
	if os.Getenv("M21_PHP") != "1" {
		return
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("absolute HYPERF_PHP_HOME required")
	}
	data, err := json.Marshal(reference)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "../validation/testdata/relations.php")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	var actual []string
	if err != nil || json.Unmarshal(out, &actual) != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("PHP validator: %v %s, want %v", err, out, expected)
	}
	t.Logf("M21 PHP validator: 10 inputs verified, failures=%q", actual)
}
