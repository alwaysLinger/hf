// Command probe emits the Go observations paired with config/probe.php.
package main

import (
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/config"
)

type observation struct {
	Case  string `json:"case"`
	Value any    `json:"value"`
}

func main() {
	repo := config.New(map[string]any{
		"client":                 map[string]any{"request": map[string]any{"timeout": 10, "verify": false, "token": nil}},
		"client.request.timeout": 999,
		"literal.key":            "only",
		"servers":                []any{map[string]any{"port": 80}, map[string]any{"port": 443}, map[string]any{"host": "local"}},
		"zones":                  []any{map[string]any{"ids": []any{2, 5}}, map[string]any{"ids": []any{9}}, []any{}},
		"mode":                   "legacy",
		"":                       "empty",
	})
	var rows []observation
	emit := func(name string, value any) {
		rows = append(rows, observation{name, value})
	}
	emit("config_nested_over_literal", repo.Get("client.request.timeout", -1))
	emit("config_literal_has", repo.Has("literal.key"))
	emit("config_literal_get", repo.Get("literal.key", "fallback"))
	emit("config_null_has", repo.Has("client.request.token"))
	emit("config_null_get", repo.Get("client.request.token", "fallback"))
	emit("config_null_child_missing", repo.Get("client.request.token.id", "absent"))
	emit("config_missing_has", repo.Has("client.request.unknown"))
	emit("config_false_get", repo.Get("client.request.verify", true))
	emit("config_lazy_default", repo.Get("unknown", func() any { return repo.Get("mode", nil) }))
	emit("config_empty_key", repo.Get("", nil))
	emit("config_list_index", repo.Get("servers.1.port", nil))
	emit("config_list_index_padded", repo.Has("servers.01.port"))
	emit("config_wildcard_has", repo.Has("servers.*.port"))
	emit("config_wildcard_get", repo.Get("servers.*.port", -1))
	emit("config_double_wildcard", repo.Get("zones.*.ids.*", nil))
	emit("config_wildcard_scalar", repo.Get("mode.*", "missing"))

	repo.Set("client.request.timeout", 0)
	emit("config_overwrite_siblings", repo.Get("client.request", nil))
	repo.Set("literal.key", "created")
	emit("config_literal_write", repo.Get("literal", nil))
	repo.Set("mode.active", true)
	emit("config_replace_scalar", repo.Get("mode", nil))
	repo.Set("client.request.token.id", nil)
	emit("config_replace_null", repo.Get("client.request.token", nil))
	repo.Set("client..name", "client-a")
	emit("config_empty_segment", repo.Get("client..name", nil))
	repo.Set("servers.3.port", 22)
	emit("config_list_append", repo.Get("servers.*.port", nil))
	repo.Set("servers.*.tls", map[string]any{"enabled": true})
	repo.Set("servers.0.tls.enabled", false)
	emit("config_wildcard_write", repo.Get("servers.*.tls.enabled", nil))
	repo.Set("servers.7.port", 8080)
	emit("config_sparse_gap", repo.Has("servers.6"))
	emit("config_sparse_write", repo.Get("servers.7.port", nil))
	emit("config_sparse_preserve", repo.Get("servers.1.port", nil))
	repo.Set("pool.0.weight", 1)
	repo.Set("pool.1.weight", 3)
	emit("config_new_list", repo.Get("pool", nil))
	repo.Set("missing.*.child", 1)
	emit("config_wildcard_no_children", repo.Get("missing", nil))

	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
