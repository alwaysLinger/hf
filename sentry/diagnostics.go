package sentry

import (
	"errors"
	"reflect"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Diagnostics controls one client's optional exception details. Summary runs
// synchronously on returned errors only. It must be concurrency-safe and
// return reviewed, non-sensitive text, never the original error message.
type Diagnostics struct {
	Summary       func(error) string
	InAppPrefixes []string
}

// SetDiagnostics replaces this client's policy. Each prefix is a Go package
// import path and includes its subpackages. Empty prefixes are ignored.
func (c *Client) SetDiagnostics(d Diagnostics) {
	var prefixes []string
	for _, path := range d.InAppPrefixes {
		if path = strings.TrimRight(strings.TrimSpace(path), "/"); path != "" {
			prefixes = append(prefixes, path)
		}
	}
	d.InAppPrefixes = prefixes
	c.diagnostics.Store(&d)
}

func (d *Diagnostics) inApp(function string) bool {
	for _, p := range d.InAppPrefixes {
		if strings.HasPrefix(function, p+".") || strings.HasPrefix(function, p+"/") {
			return true
		}
	}
	return false
}

func (d *Diagnostics) summary(err error, fallback string) (value string) {
	value = fallback
	if d == nil || d.Summary == nil {
		return
	}
	// A faulty diagnostic callback must not suppress the original event.
	defer func() { recover() }()
	text := d.Summary(err)
	if len(text) <= 256 && utf8.ValidString(text) && strings.TrimSpace(text) != "" &&
		strings.IndexFunc(text, unicode.IsControl) < 0 && !strings.ContainsAny(text, "\u2028\u2029") {
		value = text
	}
	return
}

type stackError struct {
	error
	pcs []uintptr
}

func (e *stackError) Unwrap() error { return e.error }

// WithStack saves up to 32 return PCs at the call site. It preserves nil and
// errors.Is/As and does not opt the error text into reporting.
func WithStack(err error) error {
	if err == nil {
		return nil
	}
	pcs := make([]uintptr, 32)
	return &stackError{err, pcs[:runtime.Callers(2, pcs)]}
}

func origin(err error) (pcs []uintptr, typ string) {
	// A user-provided As or Unwrap method can panic. Keep the capture stack.
	defer func() { recover() }()
	var source *stackError
	if !errors.As(err, &source) || source == nil {
		return nil, ""
	}
	// A direct WithStack annotation must not group unrelated error types
	// under the wrapper's type. Retain ordinary application wrappers.
	for {
		w, ok := err.(*stackError)
		if !ok {
			break
		}
		err = w.error
	}
	t := reflect.TypeOf(err)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return source.pcs, t.Name()
}
