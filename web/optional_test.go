package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hyperf/hf/validation"
)

func optionalRequest(body string) *http.Request {
	r := httptest.NewRequest("PATCH", "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestBindOptionalPresence(t *testing.T) {
	type patch struct {
		ID      int               `bind:"path,id"`
		DryRun  bool              `bind:"query,dry"`
		Name    string            `bind:"json,name"`
		Enabled Optional[bool]    `bind:"json,enabled,optional" json:"enabled,omitempty"`
		Quota   Optional[int8]    `bind:"json,quota,optional" json:"quota"`
		Remark  Optional[*string] `bind:"json,remark,optional" json:"remark"`
	}
	for _, tc := range []struct {
		body          string
		present, null bool
	}{
		{`{"name":"x"}`, false, false},
		{`{"name":"x","enabled":false,"quota":0,"remark":null}`, true, true},
		{`{"name":"x","enabled":false,"quota":0,"remark":""}`, true, false},
	} {
		r := optionalRequest(tc.body)
		r.SetPathValue("id", "42")
		r.URL.RawQuery = "dry=true"
		v, err := Bind(r, 128, validation.FormRequest[patch]{Authorize: validation.Allow})
		if err != nil || v.ID != 42 || !v.DryRun || v.Name != "x" {
			t.Fatalf("%s: %+v, %v", tc.body, v, err)
		}
		enabled, hasEnabled := v.Enabled.Get()
		quota, hasQuota := v.Quota.Get()
		remark, hasRemark := v.Remark.Get()
		if hasEnabled != tc.present || hasQuota != tc.present || hasRemark != tc.present ||
			enabled || quota != 0 ||
			(remark == nil) != (!tc.present || tc.null) || (remark != nil && *remark != "") {
			t.Errorf("%s: unexpected values or presence %+v", tc.body, v)
		}
	}
}

// Binding and validation must use the underlying scalar, even through a pointer.
type patchText string

func (*patchText) UnmarshalJSON([]byte) error  { return errors.New("unexpected custom decoder") }
func (patchText) MarshalJSON() ([]byte, error) { return []byte(`"redacted"`), nil }

func TestBindOptionalValidation(t *testing.T) {
	type patch struct {
		Enabled Optional[bool]       `bind:"json,enabled" json:"enabled,omitempty"`
		Remark  Optional[*patchText] `bind:"json,note,optional" json:"remark"`
	}
	form := validation.FormRequest[patch]{Authorize: validation.Allow, Fields: []validation.Field{
		{Path: "enabled", Rules: []validation.Rule{validation.Boolean()}},
		{Path: "remark", Nullable: true, Rules: []validation.Rule{validation.RequiredIf("enabled", false), validation.Length(1, 2)}},
	}}
	for _, tc := range []struct{ body, field, code string }{
		{`{"note":"ok"}`, "enabled", "required"},
		{`{"enabled":false}`, "remark", "required_if"},
		{`{"enabled":false,"note":null}`, "remark", "required_if"},
		{`{"enabled":true,"note":"abc"}`, "remark", "length"},
	} {
		v, err := Bind(optionalRequest(tc.body), 128, form)
		var fields *validation.Errors
		want := map[string][]string{tc.field: {tc.code}}
		if !reflect.DeepEqual(v, patch{}) || !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, want) {
			t.Errorf("%s: got %+v, %v, want zero value and errors %v", tc.body, v, err, want)
		}
	}
	v, err := Bind(optionalRequest(`{"enabled":false,"note":"好"}`), 128, form)
	if s, ok := v.Remark.Get(); err != nil || !ok || s == nil || *s != "好" {
		t.Fatal(v, err)
	}
	form.Fields[1].Rules = []validation.Rule{validation.Present(), validation.String()}
	const clear = `{"enabled":true,"note":null}`
	if _, err := Bind(optionalRequest(clear), 128, form); err != nil {
		t.Fatal("null is present and nullable", err)
	}
	form.Fields[1].Nullable = false
	v, err = Bind(optionalRequest(clear), 128, form)
	var fields *validation.Errors
	want := map[string][]string{"remark": {"string"}}
	if !reflect.DeepEqual(v, patch{}) || !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, want) {
		t.Fatal("null must reach String when not nullable", v, err)
	}
}

func TestBindOptionalStrictJSON(t *testing.T) {
	type patch struct {
		Label Optional[string] `bind:"json,label"`
		Level Optional[*uint8] `bind:"json,level,optional" json:"level"`
	}
	form := validation.FormRequest[patch]{Authorize: validation.Allow, Fields: []validation.Field{
		{Path: "level", Rules: []validation.Rule{validation.Custom("max", func(v any) bool { return v == json.Number("255") })}},
	}}
	v, err := Bind(optionalRequest(`{"label":"","level":255}`), 128, form)
	if n, ok := v.Level.Get(); err != nil || !ok || n == nil || *n != 255 {
		t.Fatal(v, err)
	}
	for _, body := range []string{
		`{"label":null}`, `{"label":3}`, `{"label":"x","level":256}`,
		`{"label":"x","level":-1}`, `{"label":"x","level":"255"}`,
		`{"label":"x","level":255,"l\u0065vel":255}`, `{"label":"x","Level":255}`,
		`{"label":"x","other":0}`, `{"label":"x"}{}`,
	} {
		v, err := Bind(optionalRequest(body), 128, form)
		var e *HTTPError
		if !errors.As(err, &e) || e.Status != 400 || !reflect.DeepEqual(v, patch{}) {
			t.Errorf("%s: %+v, %v", body, v, err)
		}
	}
}

func TestBindOptionalAuthorization(t *testing.T) {
	type patch struct {
		Flag Optional[*bool] `bind:"json,flag,optional" json:"flag"`
	}
	denied := errors.New("authorization failed")
	calls := 0
	form := validation.FormRequest[patch]{
		Authorize: func(context.Context) (bool, error) {
			calls++
			return false, denied
		},
		Fields: []validation.Field{{Path: "flag", Rules: []validation.Rule{validation.Required()}}},
	}
	_, err := Bind(optionalRequest(`{"flag":1}`), 128, form)
	var problem *HTTPError
	if !errors.As(err, &problem) || problem.Status != 400 || calls != 0 {
		t.Fatalf("invalid input: %v, authorization calls %d", err, calls)
	}
	v, err := Bind(optionalRequest(`{"flag":null}`), 128, form)
	if !errors.Is(err, denied) || calls != 1 || !reflect.DeepEqual(v, patch{}) {
		t.Fatalf("expected authorization before validation: %+v, %v, calls %d", v, err, calls)
	}
}

func TestBindOptionalConfiguration(t *testing.T) {
	type jsonField[T any] struct {
		X T `bind:"json,x,optional"`
	}
	type embedded struct{ Optional[int] }
	type embeddedPtr struct{ *Optional[int] }
	for _, dto := range []any{
		struct {
			X Optional[int] `bind:"path,x"`
		}{},
		struct {
			X Optional[int] `bind:"query,x,optional"`
		}{},
		struct {
			X Optional[int] `bind:"form,x,optional"`
		}{},
		jsonField[*Optional[int]]{},
		jsonField[Optional[**string]]{},
		jsonField[Optional[[]string]]{},
		jsonField[Optional[float64]]{},
		jsonField[Optional[any]]{},
		jsonField[Optional[Optional[int]]]{},
		jsonField[embedded]{},
		jsonField[embeddedPtr]{},
	} {
		if _, _, err := bindingFields(reflect.TypeOf(dto)); err == nil {
			t.Errorf("accepted %T", dto)
		}
	}
}
