package validation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func failures(t *testing.T, err error) *Errors {
	t.Helper()
	var result *Errors
	if !errors.As(err, &result) {
		t.Fatalf("want validation errors, got %v", err)
	}
	return result
}

func TestRulesAndErrorOrder(t *testing.T) {
	fields := []Field{
		{Path: "lines", Rules: []Rule{Required(), Array(), Length(1, 4)}},
		{Path: "lines.*.sku", Rules: []Rule{Required(), Length(3, 5), Match(regexp.MustCompile("^[A-Z]+$"))}},
		{Path: "lines.1.qty", Rules: []Rule{Integer(), Custom("positive", func(x any) bool { return x != json.Number("0") })}},
		{Path: "name", Bail: true, Rules: []Rule{String(), Match(regexp.MustCompile("^a$"))}},
	}
	input := map[string]any{"lines": []any{map[string]any{"sku": "?"}, map[string]any{"qty": 0}, map[string]any{"sku": "OKK"}}, "name": 99, "password": "private"}
	v := failures(t, Validate(input, fields...))
	order := []string{"lines.0.sku", "lines.1.sku", "lines.1.qty", "name"}
	codes := map[string][]string{"lines.0.sku": {"length", "regex"}, "lines.1.sku": {"required"}, "lines.1.qty": {"positive"}, "name": {"string"}}
	if !reflect.DeepEqual(v.Order, order) || !reflect.DeepEqual(v.Fields, codes) {
		t.Fatal(v.Order, v.Fields)
	}
	raw, err := json.Marshal(v)
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(v.Error(), "private") {
		t.Fatal(string(raw), v)
	}
}

func TestPresenceAndJSONTypes(t *testing.T) {
	fields := []Field{
		{Path: "x", Rules: []Rule{Required()}},
		{Path: "optional", Rules: []Rule{Integer()}},
		{Path: "note", Nullable: true, Rules: []Rule{String()}},
		{Path: "title", Rules: []Rule{Length(2, 2)}},
		{Path: "paid", Rules: []Rule{Required(), Boolean()}},
	}
	for _, tc := range []struct {
		value any
		ok    bool
	}{
		{0, true}, {false, true}, {"0", true}, {nil, false}, {"  ", false}, {[]any{}, false}, {map[string]any{}, false},
	} {
		err := Validate(map[string]any{"x": tc.value, "note": nil, "paid": false, "title": "深圳"}, fields...)
		if tc.ok {
			if err != nil {
				t.Fatalf("value %v: %v", tc.value, err)
			}
		} else if !reflect.DeepEqual(failures(t, err).Fields, map[string][]string{"x": {"required"}}) {
			t.Fatal(tc.value, err)
		}
	}
	for _, bad := range []any{nil, "7", 1.2, json.Number("9223372036854775808")} {
		v := failures(t, Validate(map[string]any{"optional": bad}, fields[1]))
		if v.Fields["optional"][0] != "integer" {
			t.Fatal(v.Fields)
		}
	}
}

func TestInvalidSchemaAndInput(t *testing.T) {
	for _, f := range []Field{{Path: "x"}, {Path: "x..y", Rules: []Rule{Required()}}, {Path: "*.y", Rules: []Rule{Required()}},
		{Path: "x", Rules: []Rule{Match(nil)}}, {Path: "x", Rules: []Rule{Length(3, 1)}}, {Path: "x", Rules: []Rule{Custom("bad code", nil)}}} {
		if !errors.Is(Validate(map[string]any{}, f), ErrRules) {
			t.Fatal(f.Path)
		}
	}
	for _, v := range []any{nil, []string{}, make(chan int)} {
		if !errors.Is(Validate(v), ErrInput) {
			t.Fatal(v)
		}
	}
	err := Validate(map[string]any{"items": 42},
		Field{Path: "items", Rules: []Rule{Array()}},
		Field{Path: "items.*.id", Rules: []Rule{Required()}},
	)
	if !reflect.DeepEqual(failures(t, err).Fields, map[string][]string{"items": {"array"}}) {
		t.Fatal(err)
	}
}

func TestFormRequestAuthorization(t *testing.T) {
	type input struct {
		ID int `json:"id,omitempty"`
	}
	calls := 0
	f := FormRequest[input]{Fields: []Field{{Path: "id", Rules: []Rule{Required(), Custom("count", func(v any) bool { calls++; return true })}}}}
	ctx := t.Context()
	if err := f.Validate(ctx, input{1}); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	f.Authorize = func(context.Context) (bool, error) { return false, nil }
	if err := f.Validate(ctx, input{1}); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	bad := errors.New("backend")
	f.Authorize = func(context.Context) (bool, error) { return true, bad }
	if err := f.Validate(ctx, input{1}); !errors.Is(err, bad) {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	f.Authorize = func(context.Context) (bool, error) { cancel(); return true, nil }
	if err := f.Validate(c, input{1}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := f.Validate(c, input{1}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.Authorize = Allow
	if failures(t, f.Validate(ctx, input{})).Fields["id"][0] != "required" || calls != 0 {
		t.Fatal(calls)
	}
	if err := f.Validate(ctx, input{1}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
}
