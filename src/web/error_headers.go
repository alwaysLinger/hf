package web

import (
	"errors"
	"net/http"
	"strings"
)

type errorHeaders struct {
	error
	headers http.Header
}

func (e *errorHeaders) Unwrap() error { return e.error }

// WithErrorHeaders attaches protocol metadata to an error. Only the challenge,
// allowed methods and retry delay are forwarded, and only for matching statuses.
// The outermost annotation wins. Body rendering stays with the exception chain.
func WithErrorHeaders(err error, headers http.Header) error {
	if err == nil {
		return nil
	}
	// Normalize literal header maps, including the conventional WWW spelling.
	snapshot := make(http.Header, 3)
	for k, values := range headers {
		switch key := http.CanonicalHeaderKey(k); key {
		case "Www-Authenticate", "Retry-After", "Allow":
			if len(values) == 1 {
				snapshot.Set(key, values[0])
			}
		}
	}
	return &errorHeaders{err, snapshot}
}

func applyErrorHeaders(res *Response, err error) {
	var key string
	switch res.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest:
		key = "WWW-Authenticate"
	case http.StatusMethodNotAllowed:
		key = "Allow"
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		key = "Retry-After"
	default:
		return
	}
	var wrapped *errorHeaders
	value := ""
	if errors.As(err, &wrapped) {
		value = wrapped.headers.Get(key)
	}
	if res.Status == http.StatusMethodNotAllowed && value == "" {
		var he *HTTPError
		if errors.As(err, &he) && he != nil && he.Status == res.Status {
			var ok bool
			value, ok = strings.CutPrefix(he.Message, "Allow: ")
			if !ok {
				return
			}
		}
	}
	if value == "" || res.Headers.Get(key) == value || strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return
	}
	// Exception handlers may return shared, immutable response templates.
	res.Headers = res.Headers.Clone()
	if res.Headers == nil {
		res.Headers = make(http.Header)
	}
	res.Headers.Set(key, value)
}
