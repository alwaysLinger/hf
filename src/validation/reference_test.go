package validation_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/huangdijia/hyperf-go/src/resource"
	"github.com/huangdijia/hyperf-go/src/validation"
)

func TestHyperfValidationResource(t *testing.T) {
	if os.Getenv("M8_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	out, err := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/reference.php").CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}

	type view struct {
		ID     string `json:"id"`
		Amount *int   `json:"amount,omitempty"`
	}
	var reference struct {
		Failed []string `json:"failed"`
		Quoted bool     `json:"quoted_integer"`
		Rows   []view   `json:"rows"`
		Empty  []view   `json:"empty"`
	}
	if err := json.Unmarshal(out, &reference); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	input := map[string]any{"lines": []any{map[string]int{"id": 0}, map[string]string{"id": "  "}, map[string]int{}}, "paid": false}
	err = validation.Validate(input,
		validation.Field{Path: "lines.*.id", Rules: []validation.Rule{validation.Required()}},
		validation.Field{Path: "paid", Rules: []validation.Rule{validation.Required()}},
	)
	var v *validation.Errors
	if !errors.As(err, &v) || !slices.Equal(v.Order, reference.Failed) || !slices.Equal(v.Order, []string{"lines.1.id", "lines.2.id"}) {
		t.Fatal(v, reference.Failed)
	}
	err = validation.Validate(map[string]string{"id": "7"}, validation.Field{Path: "id", Rules: []validation.Rule{validation.Integer()}})
	if !reference.Quoted || !errors.As(err, &v) || !slices.Equal(v.Fields["id"], []string{"integer"}) {
		t.Fatal("expected quoted integer difference")
	}
	type row struct {
		id      string
		visible bool
		amount  int
	}
	project := func(r row) view { return view{r.id, resource.When(r.visible, func() int { return r.amount })} }
	rows := resource.Collection([]row{{"31", false, 14}, {"32", true, 0}}, project).Data
	empty := resource.Collection([]row(nil), project).Data
	if !reflect.DeepEqual(rows, reference.Rows) || !reflect.DeepEqual(empty, reference.Empty) {
		t.Fatalf("projection differs: %s", out)
	}
	t.Logf("Hyperf %sGo matches required order, zero/false, conditional fields and empty collection. Quoted integer: PHP accepted, Go rejected.", out)
}
