// Command review prepares a copy for a second comparison, only after strict input validation.
// Usage: review RULES EXPECT_HTTP ACTUAL_HTTP OUTPUT_HTTP.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

type rule struct {
	Case, Key, Mode string
	Values          []string
}
type row = map[string]json.RawMessage

func read(path string, dst any) {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if !json.Valid(b) || d.Decode(dst) != nil {
		panic("invalid input or config")
	}
}
func asText(b []byte) string { var v string; _ = json.Unmarshal(b, &v); return v }
func find(rs []row, k string) row {
	for _, r := range rs {
		if asText(r["case"]) == k {
			return r
		}
	}
	return nil
}
func body(r row) row { var b row; _ = json.Unmarshal([]byte(asText(r["raw"])), &b); return b }
func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func main() {
	defer func() {
		if msg := recover(); msg != nil {
			fmt.Fprintln(os.Stderr, msg)
			os.Exit(2)
		}
	}()
	if len(os.Args) != 5 {
		panic("need rules, expected, actual and new output paths")
	}
	var rules []rule
	var ref, got []row
	read(os.Args[1], &rules)
	read(os.Args[2], &ref)
	read(os.Args[3], &got)
	changed := 0
	for _, r := range rules {
		if r.Key == "" || r.Case == "" || (r.Mode != "nonblank" && r.Mode != "oneOf") {
			panic("bad rule")
		}
		a, b := find(ref, r.Case), find(got, r.Case)
		x, y := body(a), body(b)
		before, after := asText(x[r.Key]), asText(y[r.Key])
		if strings.TrimSpace(before) == "" {
			panic("bad expected field")
		}
		if strings.TrimSpace(after) == "" || before == after {
			continue
		}
		if r.Mode == "oneOf" && !slices.Contains(r.Values, after) {
			continue
		}
		y[r.Key] = x[r.Key]
		b["raw"] = encode(string(encode(y)))
		changed++
	}
	f, err := os.OpenFile(os.Args[4], os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		panic(err)
	}
	if _, err = f.Write(encode(got)); err != nil {
		panic(err)
	}
	if err = f.Close(); err != nil {
		panic(err)
	}
	fmt.Println(changed)
}
