package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Input is a request-local view of simple query parameters and decoded JSON.
// Treat maps and slices returned by these methods as read-only.
type Input struct {
	query url.Values
	body  any
}

type inputKey struct{}

// Inputs returns the view prepared by NewServer. Legacy requests have only
// query parameters. JSON numbers are json.Number, including zero.
func Inputs(r *http.Request) Input {
	if in, ok := r.Context().Value(inputKey{}).(Input); ok {
		return in
	}
	return Input{query: r.URL.Query()}
}

// Query returns the last value of a plain key, including the empty string.
func (i Input) Query(key string) (any, bool) {
	values := i.query[key]
	if len(values) == 0 {
		return nil, false
	}
	return values[len(values)-1], true
}

// Post looks up a dotted path in a JSON object or array. A JSON null is (nil, true).
func (i Input) Post(key string) (any, bool) {
	cur := i.body
	for _, segment := range strings.Split(key, ".") {
		switch v := cur.(type) {
		case map[string]any:
			var exists bool
			cur, exists = v[segment]
			if !exists {
				return nil, false
			}
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(v) || strconv.Itoa(index) != segment {
				return nil, false
			}
			cur = v[index]
		default:
			return nil, false
		}
	}
	return cur, true
}

// Get reproduces a top-level query + body union. A query key replaces
// the entire JSON subtree with the same key, even when its value is "".
func (i Input) Get(key string) (any, bool) {
	top, _, nested := strings.Cut(key, ".")
	if v, ok := i.Query(top); ok {
		if nested {
			return nil, false
		}
		return v, true
	}
	return i.Post(key)
}

func prepareInput(r *http.Request, limit int64) (*http.Request, error) {
	if err := r.Context().Err(); err != nil {
		return r, err
	}
	in := Input{query: r.URL.Query()}
	media, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	media = strings.TrimSpace(media)
	if r.Body != nil && (strings.EqualFold(media, "application/json") || strings.EqualFold(media, "text/json")) {
		data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, limit))
		if err != nil {
			if cause := r.Context().Err(); cause != nil {
				return r, cause
			}
			var oversized *http.MaxBytesError
			if errors.As(err, &oversized) {
				return r, &HTTPError{413, "JSON body too large"}
			}
			return r, &HTTPError{400, "Cannot read request body"}
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		if len(data) != 0 {
			const message = "Invalid JSON data in request body: "
			if !utf8.Valid(data) {
				return r, &HTTPError{400, message + "Malformed UTF-8 characters, possibly incorrectly encoded"}
			}
			d := json.NewDecoder(bytes.NewReader(data))
			d.UseNumber()
			if d.Decode(&in.body) != nil || d.Decode(new(any)) != io.EOF {
				return r, &HTTPError{400, message + "Syntax error"}
			}
		}
	}
	return r.WithContext(context.WithValue(r.Context(), inputKey{}, in)), nil
}
