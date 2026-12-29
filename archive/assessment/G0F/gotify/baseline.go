// Project-specific assertions on already captured Gotify evidence.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type request struct {
	Case, Method, Path, Body, Raw string
	Status                        int
	Content                       string `json:"content_type"`
}
type set struct {
	Case  string
	Items []map[string]any
}

func invalid(v any) { fmt.Fprintln(os.Stderr, v); os.Exit(2) }
func require(ok bool, label string) {
	if !ok {
		fmt.Println(label)
		os.Exit(1)
	}
}
func load(name string, into any) {
	raw, err := os.ReadFile(filepath.Join(os.Args[1], name+".json"))
	if err != nil {
		invalid(err)
	}
	if err = json.Unmarshal(raw, into); err != nil {
		invalid(err)
	}
}
func matches(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
func main() {
	if len(os.Args) != 2 {
		invalid("capture directory required")
	}
	var calls []request
	var sets []set
	load("http", &calls)
	load("rows", &sets)
	require(len(calls) == 3, "http count")
	for i, r := range calls {
		name := []string{"success", "invalid", "failed"}[i]
		body := []string{`{"message":"hello"}`, "{}", `{"message":"http-fail"}`}[i]
		if r.Case != name || r.Method != "POST" || r.Path != "/message" || r.Body != body {
			invalid("different requests")
		}
		var response map[string]any
		if err := json.Unmarshal([]byte(r.Raw), &response); err != nil {
			invalid(err)
		}
		require(r.Status == []int{200, 400, 500}[i] && r.Content == "application/json; charset=utf-8", name+" status/media")
		expected := map[string]any{"id": 1, "appid": 1, "message": "hello", "title": "test", "priority": 0, "date": "2020-01-01T00:00:00Z"}
		if i != 0 {
			desc, _ := response["errorDescription"].(string)
			require(strings.TrimSpace(desc) != "", name+" missing description")
			expected = map[string]any{"error": []string{"", "Bad Request", "Internal Server Error"}[i], "errorCode": r.Status, "errorDescription": desc}
		}
		require(matches(response, expected), name+" body")
	}
	require(len(sets) == 2, "row count")
	seen := map[string]bool{}
	for _, s := range sets {
		if seen[s.Case] || s.Case == "" {
			invalid("invalid case")
		}
		seen[s.Case] = true
		require(s.Case == "stored" || s.Case == "notified", "unknown observation")
		require(len(s.Items) == 4, s.Case+" count")
		for i, text := range []string{"hello", "before", "resume", "barrier"} {
			expected := map[string]any{"app": min(i+1, 2), "id": i + 1, "text": text}
			if s.Case == "notified" {
				expected["user"] = 1
				expected["present"] = true
			}
			require(matches(s.Items[i], expected), fmt.Sprintf("%s[%d]", s.Case, i))
		}
	}
	fmt.Println("pass")
}
