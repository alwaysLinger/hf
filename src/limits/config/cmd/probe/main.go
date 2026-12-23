// Command probe records cases where the current Go port differs from PHP.
package main

import (
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/provider"
)

type observation struct {
	Case  string `json:"case"`
	Value any    `json:"value"`
}

func main() {
	repo := config.New(nil)
	repo.Set("servers.b.port", 8082)
	repo.Set("servers.a.port", 8081)

	mixed, err := provider.Merge(
		map[string]any{"listeners": map[string]any{"audit": "AuditListener"}},
		map[string]any{"listeners": []any{"LogListener"}},
	)
	listeners := mixed["listeners"]
	if err != nil {
		listeners = map[string]any{"error": err.Error()}
	}

	base := provider.NewPriorityDefinition("Local", 1)
	_, err = provider.Merge(
		map[string]any{"dependencies": map[string]any{"Cache": base}},
		map[string]any{"dependencies": map[string]any{"Cache": provider.NewPriorityDefinition("Shared", 10)}},
	)
	if err != nil {
		panic(err)
	}

	rows := []observation{
		{"config_map_wildcard_order", repo.Get("servers.*.port", nil)},
		{"provider_mixed_array", listeners},
		{"provider_priority_input_after_merge", base.GetDefinition()},
	}
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
