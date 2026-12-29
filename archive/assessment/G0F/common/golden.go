// Command golden is a compact standard-library snapshot comparator for this trial.
// Usage: golden expect_dir capture_dir. Input is trusted project-generated JSON.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

func load(dir, name string) []map[string]any {
	data, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		panic(err)
	}
	var a []map[string]any
	if json.Unmarshal(data, &a) != nil || a == nil {
		panic("invalid array")
	}
	if name == "rows" {
		sort.Slice(a, func(i, j int) bool { return a[i]["case"].(string) < a[j]["case"].(string) })
	} else {
		for _, r := range a {
			if strings.Contains(r["content_type"].(string), "json") && r["raw"] != "" {
				var body any
				if json.Unmarshal([]byte(r["raw"].(string)), &body) != nil {
					panic("invalid body")
				}
				r["raw"] = body
			}
		}
	}
	return a
}
func main() {
	defer func() {
		if e := recover(); e != nil {
			fmt.Println("invalid", e)
			os.Exit(2)
		}
	}()
	status := 0
	for _, name := range []string{"http", "rows"} {
		want, got := load(os.Args[1], name), load(os.Args[2], name)
		if !reflect.DeepEqual(want, got) {
			fmt.Println(name, "differs")
			status = 1
		}
	}
	os.Exit(status)
}
