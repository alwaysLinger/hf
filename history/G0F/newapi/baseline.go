// Project-specific checks on the same local capture. No external packages or golden files.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
)

func load(file string, dst any) {
	b, err := os.ReadFile(filepath.Join(os.Args[1], file+".json"))
	if err != nil || json.Unmarshal(b, dst) != nil {
		fmt.Println("invalid", file)
		os.Exit(2)
	}
}
func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	var http []struct {
		Case, Method, Path, Body, Raw string
		Status                        int
		Media                         string `json:"content_type"`
	}
	var rows []struct {
		Case              string
		Visible, Physical []int
	}
	load("http", &http)
	load("rows", &rows)
	names := []string{"bad", "closed", "first", "repeat", "last"}
	ids := []string{"bad", "3", "1", "1", "2"}
	want := [][]int{{1, 2, 3}, {1, 2, 3}, {2, 3}, {2, 3}, {3}}
	if len(http) != len(names) || len(rows) != len(names) {
		fmt.Println("missing/extra record")
		os.Exit(1)
	}
	byCase := map[string][]int{}
	status := 0
	for _, r := range rows {
		if r.Case == "" || byCase[r.Case] != nil || r.Visible == nil || r.Physical == nil {
			os.Exit(2)
		}
		byCase[r.Case] = r.Visible
		if !slices.Equal(r.Physical, []int{1, 2, 3}) {
			fmt.Println(r.Case, "physical")
			status = 1
		}
	}
	for i, x := range http {
		if x.Case != names[i] || x.Method != "DELETE" || x.Path != "/api/prefill_group/"+ids[i] || x.Body != "" {
			os.Exit(2)
		}
		var body map[string]any
		if json.Unmarshal([]byte(x.Raw), &body) != nil {
			os.Exit(2)
		}
		expected := map[string]any{"success": true, "message": "", "data": nil}
		if i == 0 {
			expected = map[string]any{"success": false, "message": `strconv.Atoi: parsing "bad": invalid syntax`}
			if body["message"] == "分组 ID 不是整数" {
				expected["message"] = body["message"]
			}
		}
		if i == 1 {
			expected = map[string]any{"success": false, "message": "sql: database is closed"}
		}
		if x.Status != 200 || x.Media != "application/json; charset=utf-8" || !reflect.DeepEqual(body, expected) {
			fmt.Println(x.Case, "response")
			status = 1
		}
		if !slices.Equal(byCase[x.Case], want[i]) {
			fmt.Println(x.Case, "visible")
			status = 1
		}
	}
	os.Exit(status)
}
