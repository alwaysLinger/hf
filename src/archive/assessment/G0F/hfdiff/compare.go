package main

import (
	"encoding/json"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type issue struct {
	Code    string `json:"code"`
	Source  int    `json:"source,omitempty"`
	Target  int    `json:"target,omitempty"`
	Pointer string `json:"pointer,omitempty"`
}
type result struct {
	Mode    string  `json:"mode"`
	Outcome string  `json:"outcome"`
	Source  int     `json:"source_rows"`
	Target  int     `json:"target_rows"`
	Count   int     `json:"issues"`
	Items   []issue `json:"details"`
	paths   bool
}

func (r *result) add(code string, i, j int, ptr string) {
	r.Count++
	if !r.paths {
		ptr = ""
	}
	if len(r.Items) < 100 {
		r.Items = append(r.Items, issue{code, i, j, ptr})
	}
}

func number(x any) (int64, bool) {
	n, ok := x.(json.Number)
	if !ok {
		return 0, false
	}
	v, e := n.Int64()
	return v, e == nil && v >= 0
}
func keyOf(row object, keys []string) (string, bool) {
	parts := make([]string, len(keys))
	for i, k := range keys {
		v, ok := row[k].(string)
		if !ok || v == "" {
			return "", false
		}
		parts[i] = v
	}
	b, _ := json.Marshal(parts)
	return string(b), true
}

var methodToken = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

func validHTTP(m object) bool {
	if len(m) != 7 {
		return false
	}
	for _, k := range []string{"case", "method", "path", "body", "content_type", "raw"} {
		s, ok := m[k].(string)
		if !ok {
			return false
		}
		if (k == "method" || k == "path" || k == "case") && strings.TrimSpace(s) == "" {
			return false
		}
	}
	code, ok := number(m["status"])
	if !ok || code < 100 || code > 599 {
		return false
	}
	method, path := m["method"].(string), m["path"].(string)
	if !methodToken.MatchString(method) || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " #") {
		return false
	}
	if _, err := url.ParseRequestURI(path); err != nil {
		return false
	}
	noBody := method == "HEAD" || code < 200 || code == 204 || code == 205 || code == 304
	if noBody && m["raw"].(string) != "" {
		return false
	}
	ct := m["content_type"].(string)
	if ct == "" {
		return true
	}
	typ, _, e := mime.ParseMediaType(ct)
	if e != nil || !strings.Contains(typ, "/") {
		return false
	}
	if !noBody && (typ == "application/json" || strings.HasSuffix(typ, "+json")) {
		v, e := parse([]byte(m["raw"].(string)))
		if e != nil {
			return false
		}
		m["raw"] = v
	}
	return true
}
func validEvent(row object, n int, right bool) bool {
	if _, ok := row["done"].(bool); !ok {
		return false
	}
	if !right {
		return len(row) == n+1
	}
	_, a := number(row["attempts"])
	_, b := number(row["receipts"])
	return len(row) == n+3 && a && b
}
func (r *result) index(rows []object, keys []string, right bool) (map[string]int, []string, bool) {
	byKey := make(map[string]int, len(rows))
	order := make([]string, len(rows))
	for i, row := range rows {
		key, ok := keyOf(row, keys)
		code := ""
		switch {
		case !ok:
			code = "invalid_key"
		case byKey[key] != 0:
			code = "duplicate_key"
		case r.Mode == "http" && !validHTTP(row):
			code = "invalid_http"
		case r.Mode == "drain" && !validEvent(row, len(keys), right):
			code = "invalid_event"
		}
		if code != "" {
			if right {
				r.add(code, 0, i+1, "")
			} else {
				r.add(code, i+1, 0, "")
			}
			return nil, nil, false
		}
		byKey[key] = i + 1
		order[i] = key
	}
	return byKey, order, true
}
func (r *result) received(a, b object, i, j int) {
	tries, _ := number(b["attempts"])
	receipts, _ := number(b["receipts"])
	if !b["done"].(bool) {
		r.add("pending", i, j, "/done")
	}
	if receipts != 1 {
		r.add("receipt_count", i, j, "/receipts")
	}
	if a["done"].(bool) && tries != 0 {
		r.add("historical_retry", i, j, "/attempts")
	}
	if !a["done"].(bool) && tries == 0 {
		r.add("not_claimed", i, j, "/attempts")
	}
}

// Return the first differing position, in lexical key order. The path is
// built from field names only on explicit request. Never include scalar values.
func difference(a, b any, paths bool) (string, bool) {
	switch x := a.(type) {
	case object:
		y, ok := b.(object)
		if !ok {
			return "", true
		}
		keys := make([]string, 0, len(x)+len(y))
		for k := range x {
			keys = append(keys, k)
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			a, oa := x[k]
			b, ob := y[k]
			ptr, changed := "", !oa || !ob
			if !changed {
				ptr, changed = difference(a, b, paths)
			}
			if changed {
				if !paths {
					return "", true
				}
				return "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1") + ptr, true
			}
		}
	case []any:
		y, ok := b.([]any)
		if !ok {
			return "", true
		}
		for i := 0; i < min(len(x), len(y)); i++ {
			if p, diff := difference(x[i], y[i], paths); diff {
				return "/" + strconv.Itoa(i) + p, true
			}
		}
		if len(x) != len(y) {
			return "/" + strconv.Itoa(min(len(x), len(y))), true
		}
	default:
		return "", a != b
	}
	return "", false
}
func (r *result) compare(left, right []object, keys []string) int {
	r.Source = len(left)
	r.Target = len(right)
	if len(left) == 0 {
		r.add("empty_source", 0, 0, "")
		return 2
	}
	a, x, ok := r.index(left, keys, false)
	if !ok {
		return 2
	}
	b, y, ok := r.index(right, keys, true)
	if !ok {
		return 2
	}
	if r.Mode == "http" {
		last := 0
		for i, k := range x {
			j := b[k]
			if j == 0 {
				continue
			}
			if j <= last {
				r.add("request_order", i+1, j, "")
				return 2
			}
			last = j
			for _, f := range []string{"method", "path", "body"} {
				if left[i][f] != right[j-1][f] {
					r.add("request_mismatch", i+1, j, "/"+f)
					return 2
				}
			}
		}
	}
	for i, k := range x {
		j := b[k]
		if j == 0 {
			r.add("missing", i+1, 0, "")
			continue
		}
		l, h := left[i], right[j-1]
		switch r.Mode {
		case "http":
			for _, f := range []string{"status", "content_type", "raw"} {
				if p, diff := difference(l[f], h[f], r.paths); diff {
					code := f
					if f == "raw" {
						code = "response_body"
					}
					r.add(code, i+1, j, "/"+f+p)
				}
			}
		case "rows":
			if p, diff := difference(l, h, r.paths); diff {
				r.add("row_value", i+1, j, p)
			}
		case "drain":
			r.received(l, h, i+1, j)
		}
	}
	for j, k := range y {
		if a[k] == 0 {
			r.add("extra", 0, j+1, "")
		}
	}
	if r.Count > 0 {
		return 1
	}
	return 0
}
