package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hyperf/hf/validation"
)

// Bind reads a flat struct with explicit bind:"source,name[,optional]" tags.
// Sources are path, query and at most one of form or json. Keys are exact.
// The limit applies separately to the raw query and body. Bind consumes the
// body, validates only present values using their JSON field names, and
// returns the zero value on every failure. Use [Optional] for JSON fields
// whose presence must also be available after binding.
func Bind[T any](r *http.Request, limit int64, form validation.FormRequest[T]) (T, error) {
	var zero, value T
	if err := r.Context().Err(); err != nil {
		return zero, err
	}
	if limit <= 0 {
		return zero, errors.New("web: missing binding limit")
	}

	fields, bodyType, err := bindingFields(reflect.TypeFor[T]())
	if err != nil {
		return zero, err
	}
	if int64(len(r.URL.RawQuery)) > limit {
		return zero, &HTTPError{414, "query too large"}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return zero, &HTTPError{400, "invalid query"}
	}
	post, obj, err := bindingBody(r, limit, bodyType)
	if err != nil {
		return zero, err
	}

	dest := reflect.ValueOf(&value).Elem()
	// Validate a presence map so missing optional fields stay missing, and
	// explicit zero / false survive even when output uses omitempty.
	present := make(map[string]any, len(fields))
	rules := make([]validation.Field, 0, len(fields)+len(form.Fields))
	for i, field := range fields {
		dst := dest.Field(i)
		found, ok := false, false
		switch field.source {
		case "path":
			if raw := r.PathValue(field.key); raw != "" {
				// The Hyperf router installs escaped path segments.
				decoded, e := url.PathUnescape(raw)
				found, ok = true, e == nil && bindText(dst, []string{decoded})
			}
		case "form", "query":
			values := query
			if field.source == "form" {
				values = post
			}
			if list, exists := values[field.key]; exists {
				found, ok = true, bindText(dst, list)
				delete(values, field.key)
			}
		case "json":
			if raw, exists := obj[field.key]; exists {
				if dst.Kind() == reflect.Struct {
					dst = dst.Addr().Interface().(optionalField).bindTarget()
				}
				found, ok = true, bindRawJSON(dst, raw)
				delete(obj, field.key)
			}
		}
		if found {
			if !ok {
				return zero, &HTTPError{400, "invalid or repeated parameter"}
			}
			present[field.name] = bindingValue(dst)
		} else if !field.optional {
			rules = append(rules, validation.Field{Path: field.name, Rules: []validation.Rule{validation.Required()}})
		}
	}
	if len(query)+len(post)+len(obj) != 0 {
		return zero, &HTTPError{400, "unknown parameter"}
	}
	check := validation.FormRequest[map[string]any]{Authorize: form.Authorize, Fields: append(rules, form.Fields...)}
	if err := check.Validate(r.Context(), present); err != nil {
		return zero, err
	}
	return value, nil
}

// Use built-in values for validation. A named field's MarshalJSON or
// MarshalText may redact the value when the DTO is serialized for output.
func bindingValue(v reflect.Value) any {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Slice:
		return v.Interface().([]string)
	default:
		return v.Uint()
	}
}

type bindingField struct {
	source, key, name string
	optional          bool
}

func bindingFields(t reflect.Type) ([]bindingField, string, error) {
	if t.Kind() != reflect.Struct || t.NumField() == 0 {
		return nil, "", errors.New("web: expected a non-empty struct")
	}
	var fields []bindingField
	var bodyType string
	names := map[string]bool{}
	keys := map[[2]string]bool{}
	for i := range t.NumField() {
		f := t.Field(i)
		bad := fmt.Errorf("web: invalid binding for %s.%s", t, f.Name)
		source, rest, _ := strings.Cut(f.Tag.Get("bind"), ",")
		key, opt, hasOpt := strings.Cut(rest, ",")
		name, flags, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" {
			name = f.Name
		}
		pair := [2]string{source, key}
		if !f.IsExported() || f.Anonymous || !parameter.MatchString(key) || !parameter.MatchString(name) ||
			(hasOpt && opt != "optional") || (flags != "" && flags != "omitempty") || keys[pair] || names[name] {
			return nil, "", bad
		}
		switch source {
		case "path", "query":
		case "form", "json":
			if bodyType != "" && bodyType != source {
				return nil, "", bad
			}
			bodyType = source
		default:
			return nil, "", bad
		}
		typ := f.Type
		if typ.Kind() == reflect.Struct {
			elem, ok := optionalElement(typ)
			if !ok || source != "json" {
				return nil, "", bad
			}
			typ = elem
		}
		switch typ.Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		case reflect.Slice:
			if f.Type != reflect.TypeFor[[]string]() || source == "path" {
				return nil, "", bad
			}
		default:
			return nil, "", bad
		}
		keys[pair], names[name] = true, true
		fields = append(fields, bindingField{source, key, name, hasOpt})
	}
	return fields, bodyType, nil
}

func bindingBody(r *http.Request, limit int64, source string) (url.Values, map[string]json.RawMessage, error) {
	if source != "" {
		want := "application/json"
		if source == "form" {
			want = "application/x-www-form-urlencoded"
		}
		typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		charset := params["charset"]
		if len(r.Header.Values("Content-Type")) != 1 || err != nil || typ != want || (charset != "" && !strings.EqualFold(charset, "utf-8")) {
			return nil, nil, &HTTPError{415, "expected " + want}
		}
	}
	var body []byte
	if r.Body != nil {
		data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, limit))
		if cause := r.Context().Err(); cause != nil {
			return nil, nil, cause
		}
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return nil, nil, &HTTPError{413, "request body too large"}
		}
		if err != nil {
			return nil, nil, &HTTPError{400, "cannot read request body"}
		}
		body = data
	}
	switch source {
	case "form":
		if post, err := url.ParseQuery(string(body)); err == nil {
			return post, nil, nil
		}
	case "json":
		if obj, ok := bindingObject(body); ok {
			return nil, obj, nil
		}
	case "":
		if len(body) == 0 {
			return nil, nil, nil
		}
	}
	return nil, nil, &HTTPError{400, "invalid request body"}
}

// Inspect keys before ordinary JSON decoding can overwrite duplicates or
// match struct fields case-insensitively. Bind accepts flat objects only.
func bindingObject(data []byte) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') || !utf8.Valid(data) {
		return nil, false
	}
	obj := map[string]json.RawMessage{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		var raw json.RawMessage
		if err != nil || !ok || obj[key] != nil || d.Decode(&raw) != nil {
			return nil, false
		}
		obj[key] = raw
	}
	end, err := d.Token()
	return obj, err == nil && end == json.Delim('}') && d.Decode(new(json.RawMessage)) == io.EOF
}

func bindRawJSON(dst reflect.Value, raw json.RawMessage) bool {
	if bytes.Equal(raw, []byte("null")) {
		return dst.Kind() == reflect.Pointer
	}
	if dst.Kind() == reflect.Pointer {
		dst.Set(reflect.New(dst.Type().Elem()))
		dst = dst.Elem()
	}
	if dst.Kind() == reflect.Slice {
		var items []*string
		if json.Unmarshal(raw, &items) != nil {
			return false
		}
		values := make([]string, len(items))
		for i, item := range items {
			if item == nil {
				return false
			}
			values[i] = *item
		}
		dst.Set(reflect.ValueOf(values))
		return true
	}
	// Decode the underlying primitive, never a user-defined UnmarshalJSON.
	if dst.Kind() == reflect.String {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return false
		}
		dst.SetString(s)
		return true
	}
	return bindText(dst, []string{string(raw)})
}

func bindText(dst reflect.Value, values []string) bool {
	for _, v := range values {
		if !utf8.ValidString(v) {
			return false
		}
	}
	if dst.Kind() == reflect.Slice {
		dst.Set(reflect.ValueOf(values))
		return true
	}
	if len(values) != 1 {
		return false
	}
	s := values[0]
	switch dst.Kind() {
	case reflect.String:
		dst.SetString(s)
	case reflect.Bool:
		if s != "true" && s != "false" {
			return false
		}
		dst.SetBool(s == "true")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, dst.Type().Bits())
		if err != nil {
			return false
		}
		dst.SetInt(n)
	default:
		n, err := strconv.ParseUint(s, 10, dst.Type().Bits())
		if err != nil {
			return false
		}
		dst.SetUint(n)
	}
	return true
}
