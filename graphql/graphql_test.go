package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	gql "github.com/graphql-go/graphql"
)

func TestBatchAndPartialError(t *testing.T) {
	type key struct{}
	var calls atomic.Int32
	schema, err := gql.NewSchema(gql.SchemaConfig{Query: gql.NewObject(gql.ObjectConfig{Name: "Query", Fields: gql.Fields{
		"lookup": {Type: gql.String, Args: gql.FieldConfigArgument{"id": {Type: gql.NewNonNull(gql.String)}}, Resolve: func(p gql.ResolveParams) (any, error) {
			return p.Context.Value(key{}).(*Loader[string, string]).Load(p.Args["id"].(string)), nil
		}},
		"fail": {Type: gql.String, Resolve: func(gql.ResolveParams) (any, error) { return nil, errors.New("unavailable") }},
	}})})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := Endpoint{Schema: schema, MaxBytes: 512, Prepare: func(ctx context.Context) context.Context {
		return context.WithValue(ctx, key{}, NewLoader(ctx, 2, func(ctx context.Context, keys []string) (map[string]string, error) {
			calls.Add(1)
			if len(keys) != 2 {
				return nil, errors.New("expected two distinct keys")
			}
			return map[string]string{"a": "ok"}, nil
		}))
	}}
	for i := 1; i <= 2; i++ {
		r := httptest.NewRequest("POST", "/graphql", strings.NewReader(`{"query":"query X($a:String!){ one:lookup(id:$a) two:lookup(id:$a) missing:lookup(id:\"z\") fail } query Y{fail}","variables":{"a":"a"},"operationName":"X"}`))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		res, err := endpoint.Handle(r)
		var got struct {
			Data   map[string]any
			Errors []struct{ Path []string }
		}
		if err != nil || res.Status != 200 || json.Unmarshal(res.Body, &got) != nil || len(got.Data) != 4 || got.Data["one"] != "ok" || got.Data["two"] != "ok" || got.Data["missing"] != nil || got.Data["fail"] != nil || len(got.Errors) != 1 || strings.Join(got.Errors[0].Path, "") != "fail" || int(calls.Load()) != i {
			t.Fatal(err, string(res.Body), calls.Load())
		}
	}
}

func TestEndpointLimits(t *testing.T) {
	schema, err := gql.NewSchema(gql.SchemaConfig{Query: gql.NewObject(gql.ObjectConfig{Name: "Query", Fields: gql.Fields{"hello": {Type: gql.String}}})})
	if err != nil {
		t.Fatal(err)
	}
	e := Endpoint{Schema: schema, MaxBytes: 30}
	for _, tc := range []struct {
		method, media, body string
		status              int
	}{
		{"POST", "application/json; charset", "{}", 415},
		{"GET", "", "", 405}, {"POST", "text/plain", "{}", 415}, {"POST", "application/json", "[]", 400}, {"POST", "application/json", "{}{}", 400}, {"POST", "application/json", strings.Repeat("x", 31), 413}, {"POST", "application/json", `{"query":"{bad}"}`, 200},
	} {
		r := httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		res, err := e.Handle(r)
		if err != nil || res.Status != tc.status || tc.status == 200 && !strings.Contains(string(res.Body), "errors") {
			t.Fatal(tc, err, string(res.Body))
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	load := NewLoader(ctx, 1, func(context.Context, []int) (map[int]int, error) { return nil, errors.New("failed") })
	f := load.Load(1)
	if _, err := f(); err == nil {
		t.Fatal("missing batch error")
	}
	if _, err := load.Load(2)(); err == nil {
		t.Fatal("limit ignored")
	}
	cancel()
	if _, err := f(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
