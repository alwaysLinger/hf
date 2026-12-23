// Command probe exercises the same public operations as contextx/probe.php.
package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/huangdijia/hyperf-go/src/contextx"
)

type row struct {
	Case  string `json:"case"`
	Value any    `json:"value"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	var rows []row
	record := func(name string, value any) {
		rows = append(rows, row{name, value})
	}

	parent := contextx.New(context.Background())
	record("missing_default", contextx.Get(parent, "probe", "fallback"))
	record("missing_has", contextx.Has(parent, "probe"))
	must(contextx.Set(parent, "probe", "first"))
	record("set_get", contextx.Get(parent, "probe", nil))
	must(contextx.Set(parent, "probe", "second"))
	record("overwrite", contextx.Get(parent, "probe", nil))
	for _, tc := range []row{{"zero", 0}, {"false", false}, {"empty_string", ""}, {"null", nil}} {
		must(contextx.Set(parent, "probe", tc.Value))
		record(tc.Case+"_has", contextx.Has(parent, "probe"))
		record(tc.Case+"_get", contextx.Get(parent, "probe", "fallback"))
	}
	must(contextx.Set(parent, "probe", "present"))
	contextx.Destroy(parent, "probe")
	record("destroy_has", contextx.Has(parent, "probe"))
	contextx.Destroy(parent, "probe")
	record("destroy_again", contextx.Get(parent, "probe", nil))

	must(contextx.Set(parent, "trace", "parent"))
	must(contextx.Set(parent, "counter", 10))
	must(contextx.Set(parent, "nullable", nil))
	done := make(chan struct{})
	go func() {
		defer close(done)
		child := contextx.New(parent)
		record("child_fresh", contextx.Has(child, "trace"))
		must(contextx.Set(child, "trace", "child"))
		record("child_write", contextx.Get(child, "trace", nil))
		must(contextx.Set(child, "local", "discard"))
		must(contextx.Copy(child, parent, "trace", "unknown", "trace"))
		record("copy_selected", contextx.Get(child, "trace", nil))
		record("copy_excludes", contextx.Has(child, "counter"))
		record("copy_missing", contextx.Has(child, "unknown"))
		record("copy_replaces", contextx.Has(child, "local"))
		must(contextx.Set(child, "local", "discard"))
		must(contextx.Set(child, "nullable", "discard"))
		must(contextx.Copy(child, parent))
		record("copy_all", contextx.Get(child, "counter", nil))
		record("copy_all_null", contextx.Get(child, "nullable", "fallback"))
		record("copy_all_replaces", contextx.Has(child, "local"))
		must(contextx.Set(child, "trace", "updated"))
		contextx.Destroy(child, "counter")
		record("child_after_copy", contextx.Get(child, "trace", nil))
		must(contextx.Copy(child, parent, "unknown"))
		record("copy_no_match", contextx.Has(child, "trace"))
	}()
	<-done
	record("parent_after_write", contextx.Get(parent, "trace", nil))
	record("parent_after_destroy", contextx.Get(parent, "counter", nil))
	must(contextx.Copy(parent, parent, "counter"))
	record("self_copy_kept", contextx.Get(parent, "counter", nil))
	record("self_copy_removed", contextx.Has(parent, "trace"))
	must(json.NewEncoder(os.Stdout).Encode(rows))
}
