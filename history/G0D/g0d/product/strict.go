package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"unicode/utf8"
)

type object = map[string]any

var invalid = errors.New("invalid input")

// Do not let encoding/json replace invalid surrogate escapes with U+FFFD.
func paired(s []byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		i++
		if i >= len(s) || s[i] != 'u' {
			continue
		}
		if i+4 >= len(s) {
			return false
		}
		a, e := strconv.ParseUint(string(s[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if a < 0xd800 || a > 0xdfff {
			continue
		}
		if a >= 0xdc00 || i+6 >= len(s) || s[i+1] != '\\' || s[i+2] != 'u' {
			return false
		}
		b, e := strconv.ParseUint(string(s[i+3:i+7]), 16, 16)
		if e != nil || b < 0xdc00 || b > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}

// Token parsing keeps duplicate names visible and large numbers lossless.
func parse(b []byte) (any, error) {
	if !utf8.Valid(b) || !paired(b) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	remaining := 150000
	var walk func(int) (any, error)
	walk = func(depth int) (any, error) {
		remaining--
		if depth > 64 || remaining < 0 {
			return nil, invalid
		}
		t, e := d.Token()
		if e != nil {
			return nil, invalid
		}
		switch t {
		case json.Delim('{'):
			m := object{}
			for d.More() {
				k, e := d.Token()
				s, ok := k.(string)
				if e != nil || !ok {
					return nil, invalid
				}
				if _, exists := m[s]; exists {
					return nil, invalid
				}
				v, e := walk(depth + 1)
				if e != nil {
					return nil, invalid
				}
				m[s] = v
			}
			if t, e = d.Token(); e != nil || t != json.Delim('}') {
				return nil, invalid
			}
			return m, nil
		case json.Delim('['):
			a := []any{}
			for d.More() {
				v, e := walk(depth + 1)
				if e != nil {
					return nil, invalid
				}
				a = append(a, v)
			}
			if t, e = d.Token(); e != nil || t != json.Delim(']') {
				return nil, invalid
			}
			return a, nil
		}
		return t, nil
	}
	x, e := walk(0)
	if e != nil {
		return nil, invalid
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, invalid
	}
	return x, nil
}

func readArray(path string) ([]object, error) {
	const maxSize = 8 << 20
	st, e := os.Stat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > maxSize {
		return nil, invalid
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, invalid
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxSize+1))
	if e != nil || len(b) > maxSize {
		return nil, invalid
	}
	v, e := parse(b)
	a, ok := v.([]any)
	if e != nil || !ok || len(a) > 10000 {
		return nil, invalid
	}
	rows := make([]object, len(a))
	for i, r := range a {
		row, ok := r.(object)
		if !ok {
			return nil, invalid
		}
		rows[i] = row
	}
	return rows, nil
}
