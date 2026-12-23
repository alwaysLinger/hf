// Command probe records Go counterparts to the PHP ProviderConfig observations.
package main

import (
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/provider"
)

type config = map[string]any

type observation struct {
	Case  string `json:"case"`
	Value any    `json:"value"`
}

func must(c config, err error) config {
	if err != nil {
		panic(err)
	}
	return c
}

func main() {
	priority := provider.NewPriorityDefinition
	calls := 0
	first := func() config {
		calls++
		return config{
			"listeners":   []any{"L1", "Common"},
			"annotations": config{"scan": config{"paths": []any{"src"}}, "enabled": false},
			"hook":        "first",
			"dependencies": config{
				"Log":       "A",
				"Store":     "Plain",
				"Cache":     priority("Low", -10),
				"Transport": priority("Early", 1),
				"File":      priority("Disk", 6),
			},
		}
	}
	second := func() config {
		return config{
			"listeners":   []any{"Common", "L2"},
			"annotations": config{"scan": config{"paths": []any{"app"}, "ignore": []any{"tests"}}, "enabled": true},
			"hook":        []any{"next", "last"},
			"dependencies": config{
				"Log":       "B",
				"Store":     priority("Preferred", -5),
				"Cache":     priority("High", -2),
				"Transport": priority("Late", 5),
				"File":      priority("Disk", 1),
			},
		}
	}
	third := func() config {
		return config{
			"dependencies": config{
				"Store":     "PlainAgain",
				"Cache":     priority("Tied", -2),
				"Transport": priority("Early", 5),
				"File":      priority("Memory", 4),
			},
		}
	}
	var rows []observation
	emit := func(name string, value any) { rows = append(rows, observation{name, value}) }
	emit("provider_empty", len(must(provider.LoadProviders())))
	emit("provider_skip_invalid", len(must(provider.LoadProviders(nil, nil, nil))))
	merged := must(provider.LoadProviders(first, second, third))
	emit("provider_append", merged["listeners"])
	emit("provider_recursive", merged["annotations"])
	emit("provider_scalar_list", merged["hook"])
	deps := merged["dependencies"].(config)
	p := func(key string) provider.PriorityDefinition {
		return deps[key].(provider.PriorityDefinition)
	}
	emit("provider_plain_last", deps["Log"])
	emit("provider_priority_beats_plain", p("Store").GetDefinition())
	emit("provider_negative_tie", p("Cache").GetDefinition())
	emit("provider_negative_candidates", p("Cache").GetDependencies())
	emit("provider_raise_keeps_order", p("Transport").GetDefinition())
	emit("provider_raise_candidates", p("Transport").GetDependencies())
	emit("provider_lower_ignored", p("File").GetDefinition())
	emit("provider_lower_candidates", p("File").GetDependencies())
	again := must(provider.LoadProviders(first, first))
	emit("provider_duplicate_list", again["listeners"])
	emit("provider_duplicate_calls", calls)
	reverse := must(provider.LoadProviders(second, first))
	emit("provider_order_reversed", reverse["dependencies"].(config)["Log"])
	direct := must(provider.Merge(
		config{"nested": config{"dependencies": config{"K": "first"}}, "flag": nil, "publish": []any{config{"id": 1}}},
		config{"nested": config{"dependencies": config{"K": "second"}}, "flag": false, "publish": []any{config{"id": 2}}},
		config{"flag": 0},
	))
	emit("provider_nested_dependencies", direct["nested"])
	emit("provider_repeated_scalar", direct["flag"])
	emit("provider_list_of_maps", direct["publish"])
	candidates := priority("A", 0).Merge(priority("B", 4))
	multi := must(provider.Merge(
		config{"dependencies": config{"K": priority("C", -1)}},
		config{"dependencies": config{"K": candidates}},
		config{"dependencies": config{"K": priority("C", 8)}},
	))
	result := multi["dependencies"].(config)["K"].(provider.PriorityDefinition)
	emit("provider_merged_candidates", result.GetDependencies())
	emit("provider_merged_winner", result.GetDefinition())
	if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
		panic(err)
	}
}
