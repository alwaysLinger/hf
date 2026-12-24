package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/validation"
)

type bindUpdate struct {
	Key    string   `bind:"path,key" json:"key"`
	Page   uint8    `bind:"query,page,optional" json:"page,omitempty"`
	Tag    []string `bind:"query,tag,optional" json:"tags"`
	Name   string   `bind:"json,name" json:"name"`
	Units  int8     `bind:"json,units" json:"units"`
	Active bool     `bind:"json,active" json:"active"`
	Labels []string `bind:"json,labels,optional" json:"labels"`
}

func TestBindServer(t *testing.T) {
	form := validation.FormRequest[bindUpdate]{Authorize: validation.Allow, Fields: []validation.Field{
		{Path: "name", Rules: []validation.Rule{validation.Required(), validation.Length(2, 5)}},
		{Path: "page", Rules: []validation.Rule{validation.Custom("positive", func(v any) bool { return v != json.Number("0") })}},
	}}
	route := Route{Method: "POST", Pattern: "/users/{key}", Handle: func(r *http.Request) (Response, error) {
		v, err := Bind(r, 100, form)
		if err != nil {
			if !reflect.DeepEqual(v, bindUpdate{}) {
				t.Fatal("failure exposed partial value", v)
			}
			return Response{}, err
		}
		return JSON(200, v)
	}}
	app := mustServer(t, Options{Events: event.New(), Routes: []Route{route}, MaxJSONBytes: 200, Exceptions: ExceptionChain{JSONExceptions(nil)}})
	const ok = `{"name":"深圳","active":false,"units":-128,"labels":["one","two"]}`
	for _, tc := range []struct {
		query, body string
		status      int
		contains    string
	}{
		{"page=255&tag=x&tag=y+z", ok, 200, `{"key":"a%2Fb+c","page":255,"tags":["x","y z"],"name":"深圳","units":-128,"active":false,"labels":["one","two"]}`},
		{"", ok, 200, `"active":false`},
		{"page=0", ok, 422, `"page":["positive"]`},
		{"page=256", ok, 400, ""},
		{"page=-1", ok, 400, ""},
		{"page=1&%70age=2", ok, 400, ""},
		{"tag=x&tag=%ff", ok, 400, ""},
		{"page=1&bad=%", ok, 400, ""},
		{"name=private", ok, 400, ""},
		{"tag=" + strings.Repeat("a", 97), ok, 414, ""},
		{"", strings.Repeat(" ", 101) + "{}", 413, ""},
		{"", strings.Repeat(" ", 201), 413, ""},
		{"", `{"name":"x","units":0,"active":false}`, 422, `"name":["length"]`},
		{"", `{"name":"ok","units":0}`, 422, `"active":["required"]`},
		{"", `{"name":"ok","active":true,"units":128}`, 400, ""},
	} {
		req := httptest.NewRequest("POST", "/users/a%252Fb+c?"+tc.query, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.contains) || strings.Contains(rec.Body.String(), "private") {
			t.Errorf("%+v got %d %s", tc, rec.Code, rec.Body.String())
		}
	}
}

func TestBindStrictJSON(t *testing.T) {
	for _, body := range []string{
		"", "null", "[]", "{", `{} {}`, "{}!", `{"name":"` + string([]byte{0xff}) + `"}`,
		`{"name":"a","n\u0061me":"b"}`, `{"Name":"a"}`, `{"other":42}`,
		`{"name":null}`, `{"name":{"key":true}}`, `{"active":1}`, `{"active":"true"}`,
		`{"units":1.5}`, `{"units":"2"}`, `{"labels":"x"}`, `{"labels":[null]}`,
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		_, err := Bind(req, 100, validation.FormRequest[bindUpdate]{Authorize: validation.Allow})
		var problem *HTTPError
		if !errors.As(err, &problem) || problem.Status != 400 {
			t.Errorf("%s got %v", body, err)
		}
	}
}

type bindEdit struct {
	Route string `bind:"path,id" json:"route"`
	Query string `bind:"query,id" json:"query"`
	Post  string `bind:"form,id" json:"post"`
	Note  string `bind:"form,note" json:"note"`
	Tag   string `bind:"query,tag,optional" json:"tag"`
}

func bindEditRequest(query, body string) *http.Request {
	r := httptest.NewRequest("POST", "/users/1?"+query, strings.NewReader(body))
	r.SetPathValue("id", "1")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestBindForm(t *testing.T) {
	form := validation.FormRequest[bindEdit]{Authorize: validation.Allow}
	const body = "id=3&note=hello+world"
	for _, tc := range []struct {
		body   string
		limit  int64
		status int
	}{
		{body, int64(len(body)), 200},
		{body, int64(len(body)) - 1, 413},
		{"id=3", 100, 422},
		{body + "&id=4", 100, 400},
		{body + "&tag=bad", 100, 400},
		{body + "%xx", 100, 400},
		{body + "%ff", 100, 400},
	} {
		req := bindEditRequest("id=2", tc.body)
		req.ContentLength = -1
		v, err := Bind(req, tc.limit, form)
		if err == nil {
			if tc.status != 200 || v != (bindEdit{"1", "2", "3", "hello world", ""}) {
				t.Fatal(tc, v)
			}
			continue
		}
		resp, _ := JSONExceptions(nil)(req, err)
		if resp.Status != tc.status || v != (bindEdit{}) {
			t.Fatal(tc, err, v)
		}
	}
	for _, headers := range [][]string{nil, {"application/json"}, {"application/x-www-form-urlencoded; charset=gbk"}, {"application/x-www-form-urlencoded", "application/json"}} {
		req := bindEditRequest("id=2", body)
		req.Header["Content-Type"] = headers
		_, err := Bind(req, 100, form)
		var problem *HTTPError
		if !errors.As(err, &problem) || problem.Status != 415 {
			t.Fatal(headers, err)
		}
	}
}

func TestBindAuthorizationAndCancellation(t *testing.T) {
	type list struct {
		Active bool `bind:"query,active"`
	}
	newReq := func() *http.Request { return httptest.NewRequest("GET", "/?active=false", nil) }
	if _, err := Bind(newReq(), 64, validation.FormRequest[list]{}); !errors.Is(err, validation.ErrUnauthorized) {
		t.Fatal(err)
	}
	f := validation.FormRequest[list]{Authorize: validation.Allow}
	if _, err := Bind(newReq(), 64, f); err != nil {
		t.Fatal(err)
	}
	req := newReq()
	req.Body = io.NopCloser(strings.NewReader("active=true"))
	if _, err := Bind(req, 64, f); err == nil {
		t.Fatal("unexpected body")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Bind(newReq().WithContext(ctx), 64, f); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Bind(newReq(), 0, f); err == nil {
		t.Fatal("accepted zero limit")
	}
}

func TestBindConfiguration(t *testing.T) {
	for _, typ := range []any{
		0, struct{}{}, struct{ X int }{}, struct {
			X float64 `bind:"query,x"`
		}{},
		struct {
			X int `bind:"query,x"`
			Y int `bind:"query,x"`
		}{},
		struct {
			X int `bind:"form,x"`
			Y int `bind:"json,y"`
		}{},
		struct {
			X int `bind:"form,x"`
			Y int `bind:"query,y" json:"X"`
		}{},
		struct {
			X int `bind:"bad,x"`
		}{}, struct {
			X int `bind:"query,x,typo"`
		}{},
	} {
		if _, _, err := bindingFields(reflect.TypeOf(typ)); err == nil {
			t.Errorf("accepted %T", typ)
		}
	}
}

func TestHyperfBinding(t *testing.T) {
	if os.Getenv("M11_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	out, err := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/bind.php").CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}
	var ref struct {
		bindEdit
		Input string `json:"input"`
	}
	if err := json.Unmarshal(out, &ref); err != nil || ref.bindEdit != (bindEdit{"1", "2", "3", "hello world", "two"}) || ref.Input != "2" {
		t.Fatalf("unexpected reference: %v %s", err, out)
	}
	form := validation.FormRequest[bindEdit]{Authorize: validation.Allow}
	const body = "id=3&note=hello+world"
	v, err := Bind(bindEditRequest("id=2&tag=two", body), 64, form)
	if err != nil || v != ref.bindEdit {
		t.Fatal(v, err)
	}
	_, err = Bind(bindEditRequest("id=2&tag=one&tag=two", body), 64, form)
	var problem *HTTPError
	if !errors.As(err, &problem) || problem.Status != 400 {
		t.Fatal("duplicate scalar was not rejected", err)
	}
	t.Logf("Hyperf %sGo matches route/query/post. PHP parse_str keeps the last tag and input prefers query. Go rejects repeated scalar tag (400) and requires explicit sources.", out)
}

func TestBindGlobalJSONLimit(t *testing.T) {
	type payload struct {
		X string `bind:"json,x,optional" json:"x"`
	}
	form := validation.FormRequest[payload]{Authorize: validation.Allow}
	for name, bind := range map[string]func(*http.Request, int64, validation.FormRequest[payload]) (payload, error){
		"Bind": Bind[payload], "BindJSON": BindJSON[payload],
	} {
		t.Run(name, func(t *testing.T) {
			route := Route{Method: "POST", Pattern: "/", Handle: func(r *http.Request) (Response, error) {
				v, err := bind(r, 128, form)
				if err != nil {
					return Response{}, err
				}
				return JSON(200, v)
			}}
			app := mustServer(t, Options{Events: event.New(), Routes: []Route{route}, MaxJSONBytes: 4, Exceptions: ExceptionChain{JSONExceptions(nil)}})
			for _, typ := range []string{"application/json", "application/json ; charset=utf-8", "Application/JSON\t; charset=utf-8"} {
				for body, status := range map[string]int{`{"x":"a"}`: 413, `{}`: 200} {
					req := httptest.NewRequest("POST", "/", strings.NewReader(body))
					req.Header.Set("Content-Type", typ)
					rec := httptest.NewRecorder()
					app.ServeHTTP(rec, req)
					if rec.Code != status {
						t.Errorf("type %q body %q got %d", typ, body, rec.Code)
					}
				}
			}
		})
	}
}

type bindSecret string

func (bindSecret) MarshalJSON() ([]byte, error) { return []byte(`"redacted"`), nil }

type bindMask string

func (bindMask) MarshalText() ([]byte, error) { return []byte("redacted"), nil }

func TestBindChecksUnderlyingValues(t *testing.T) {
	type payload struct {
		Secret bindSecret `bind:"json,secret" json:"secret"`
		Mask   bindMask   `bind:"query,mask" json:"mask"`
	}
	form := validation.FormRequest[payload]{Authorize: validation.Allow, Fields: []validation.Field{
		{Path: "secret", Rules: []validation.Rule{validation.Length(5, 10)}},
		{Path: "mask", Rules: []validation.Rule{validation.Length(5, 10)}},
	}}
	req := httptest.NewRequest("POST", "/?mask=b", strings.NewReader(`{"secret":"a"}`))
	req.Header.Set("Content-Type", "application/json")
	got, err := Bind(req, 128, form)
	var fields *validation.Errors
	if got != (payload{}) || !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, map[string][]string{"secret": {"length"}, "mask": {"length"}}) {
		t.Fatalf("expected both original strings to fail length validation, got %v", err)
	}
}
