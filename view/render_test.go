package view

import (
	"fmt"
	"sync"
	"testing"
)

func TestConcurrentEscapingAndBuffer(t *testing.T) {
	files := map[string]string{"page": `<a href="{{.URL}}">{{template "part" .}}</a>`, "part": "{{.Name}}"}
	r, err := New(files)
	if err != nil {
		t.Fatal(err)
	}
	files["part"] = "stale"
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			got, err := r.Render("page", map[string]any{"URL": "legacy:order-1", "Name": fmt.Sprintf("<user%d>", i)})
			if err != nil || got != fmt.Sprintf(`<a href="#ZgotmplZ">&lt;user%d&gt;</a>`, i) {
				t.Errorf("%s %v", got, err)
			}
		})
	}
	wg.Wait()
	if got, err := r.Render("page", map[string]string{"URL": "/"}); got != "" || err == nil {
		t.Fatal("partial response leaked", got, err)
	}
	if _, err := r.Render("unknown", nil); err == nil {
		t.Fatal("unknown template accepted")
	}
	if _, err := New(map[string]string{"page": `{{define "part"}}overridden{{end}}`}); err == nil {
		t.Fatal("cross-file declaration accepted")
	}
}
