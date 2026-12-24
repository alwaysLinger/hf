package validation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// One payload is sent to both implementations. Failure strings include the
// fully expanded paths and stable rule codes in their observed order.
type validationCase struct {
	Input         json.RawMessage `json:"input"`
	Path          string          `json:"path"`
	PHP           string          `json:"rule"`
	field         Field
	want, phpWant string
}

func validationCases() []validationCase {
	var cases []validationCase
	add := func(input, path, php string, r Rule, want string, phpWant ...string) {
		expected := want
		if len(phpWant) > 0 {
			expected = phpWant[0]
		}
		f := Field{Path: path, Rules: []Rule{r}, Nullable: strings.HasPrefix(php, "nullable|")}
		cases = append(cases, validationCase{json.RawMessage(input), path, php, f, want, expected})
	}
	add(`{}`, "x", "present", Present(), "x:present")
	add(`{"x":null}`, "x", "present", Present(), "")
	add(`{"x":null}`, "x", "missing", Missing(), "x:missing")
	add(`{}`, "x", "missing", Missing(), "")
	add(`{}`, "x", "filled", Filled(), "")
	add(`{"x":false}`, "x", "filled", Filled(), "")
	add(`{"x":[]}`, "x", "filled", Filled(), "x:filled")
	add(`{"x":null}`, "x", "nullable|filled", Filled(), "x:filled")
	add(`{"x":"  "}`, "x", "filled", Filled(), "x:filled")
	add(`{"x":0,"y":0}`, "x", "same:y", Same("y"), "")
	add(`{"x":0,"y":"0"}`, "x", "same:y", Same("y"), "x:same")
	add(`{"x":"a","y":"a","z":"b"}`, "x", "different:y,z", Different("y", "z"), "x:different")
	add(`{"x":1,"y":"1"}`, "x", "different:y", Different("y"), "")
	add(`{"x":"a"}`, "x", "different:y", Different("y"), "x:different")
	add(`{"x":"a","x_confirmation":"a"}`, "x", "confirmed", Confirmed(), "")
	add(`{"x":"a","x_confirmation":"b"}`, "x", "confirmed", Confirmed(), "x:confirmed")
	add(`{"mode":"pickup"}`, "x", "required_if:mode,ship,courier", RequiredIf("mode", "ship", "courier"), "")
	add(`{"mode":"courier"}`, "x", "required_if:mode,ship,courier", RequiredIf("mode", "ship", "courier"), "x:required_if")
	add(`{"flag":true,"x":null}`, "x", "nullable|required_if:flag,true", RequiredIf("flag", true), "x:required_if")
	add(`{"flag":false,"x":0}`, "x", "required_if:flag,false", RequiredIf("flag", false), "")
	add(`{"mode":"pickup"}`, "x", "required_unless:mode,pickup", RequiredUnless("mode", "pickup"), "")
	add(`{}`, "x", "required_unless:mode,pickup", RequiredUnless("mode", "pickup"), "x:required_unless")
	add(`{"y":false}`, "x", "required_with:y,z", RequiredWith("y", "z"), "x:required_with")
	add(`{"y":" ","z":null}`, "x", "required_with:y,z", RequiredWith("y", "z"), "")
	add(`{"y":false}`, "x", "required_with_all:y,z", RequiredWithAll("y", "z"), "")
	add(`{"y":0,"z":false}`, "x", "required_with_all:y,z", RequiredWithAll("y", "z"), "x:required_with_all")
	add(`{"y":1}`, "x", "required_without:y,z", RequiredWithout("y", "z"), "x:required_without")
	add(`{"y":0,"z":false}`, "x", "required_without:y,z", RequiredWithout("y", "z"), "")
	add(`{"y":false}`, "x", "required_without_all:y,z", RequiredWithoutAll("y", "z"), "")
	add(`{"y":[]}`, "x", "required_without_all:y,z", RequiredWithoutAll("y", "z"), "x:required_without_all")
	add(`{"rows":[{"kind":"ship"},{"kind":"pickup"},{"kind":"ship","id":0},{"kind":"ship"}]}`, "rows.*.id", "required_if:rows.*.kind,ship", RequiredIf("rows.*.kind", "ship"), "rows.0.id:required_if,rows.3.id:required_if")
	add(`{"rows":[{"id":1,"source":1},{"id":2,"source":1}]}`, "rows.*.id", "same:rows.*.source", Same("rows.*.source"), "rows.1.id:same")
	add(`{"rows":[{"pin":"a","pin_confirmation":"a"},{"pin":"b"}]}`, "rows.*.pin", "confirmed", Confirmed(), "rows.1.pin:confirmed")
	add(`{"groups":[{"lines":[{"sku":"a"},{"qty":1}]},{"lines":[{},{"sku":"b"}]}]}`, "groups.*.lines.*.qty", "required_with:groups.*.lines.*.sku", RequiredWith("groups.*.lines.*.sku"), "groups.0.lines.0.qty:required_with,groups.1.lines.1.qty:required_with")
	add(`{"rows":[]}`, "rows.*.id", "required_if:rows.*.kind,ship", RequiredIf("rows.*.kind", "ship"), "")
	add(`{"x":"7"}`, "x", "integer:strict", Integer(), "x:integer")
	add(`{"x":1}`, "x", "boolean:strict", Boolean(), "x:boolean")
	// Explicit deviations from PHP defaults. An unreviewed change on either
	// side must fail the test, even if the two sides happen to converge.
	add(`{"x":"7"}`, "x", "integer", Integer(), "x:integer", "")
	add(`{"x":1}`, "x", "boolean", Boolean(), "x:boolean", "")
	add(`{"id":"1"}`, "x", "required_if:id,1", RequiredIf("id", 1), "", "x:required_if")
	add(`{"x":null}`, "x", "same:y", Same("y"), "x:same", "")
	add(`{"x":"  ","y":"a"}`, "x", "same:y", Same("y"), "x:same", "")
	return cases
}

func actualFailures(t *testing.T, c validationCase) string {
	t.Helper()
	err := Validate(c.Input, c.field)
	if err == nil {
		return ""
	}
	var list []string
	v := failures(t, err)
	for _, p := range v.Order {
		for _, code := range v.Fields[p] {
			list = append(list, p+":"+code)
		}
	}
	return strings.Join(list, ",")
}

func TestM19DependentRules(t *testing.T) {
	cases := validationCases()
	for i, c := range cases {
		if got := actualFailures(t, c); got != c.want {
			t.Errorf("case %d %s: got %q want %q", i+1, c.PHP, got, c.want)
		}
	}
	t.Logf("validation: %d cases checked with resolved paths and rule codes", len(cases))
}

func TestM19HyperfValidation(t *testing.T) {
	if os.Getenv("M19_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	cases := validationCases()
	payload, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/relations.php")
	cmd.Stdin = bytes.NewReader(payload)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}
	var results []string
	if err = json.Unmarshal(out, &results); err != nil || len(results) != len(cases) {
		t.Fatalf("invalid reference output: %v %s", err, out)
	}
	diffs := 0
	for i, c := range cases {
		got := actualFailures(t, c)
		if got != c.want || results[i] != c.phpWant {
			t.Errorf("case %d %s: Go %q (want %q), PHP %q (want %q)", i+1, c.PHP, got, c.want, results[i], c.phpWant)
		}
		if got != results[i] {
			diffs++
			t.Logf("case %d %s: Go %q PHP %q", i+1, c.PHP, got, results[i])
		}
	}
	if !t.Failed() {
		t.Logf("validation parity: %d cases, %d matched, %d intentional differences", len(cases), len(cases)-diffs, diffs)
	}
}

func TestM19DependentSchema(t *testing.T) {
	// Peer references use the resolved numeric key. Unlike the target,
	// a peer can address an object with a literal "0" property.
	input := json.RawMessage(`{"rows":[{}],"flags":{"0":{"required":true}}}`)
	if err := Validate(input, Field{Path: "rows.*.id", Rules: []Rule{RequiredIf("flags.*.required", true)}}); !slices.Equal(failures(t, err).Order, []string{"rows.0.id"}) {
		t.Fatal("numeric object key")
	}

	for _, r := range []Rule{RequiredIf("x"), RequiredUnless("key", make(chan int)), RequiredIf("x", []int{1}), RequiredWith(), RequiredWith(""), RequiredWithout("*"), Same("x..y"), Different("x", "y*"), Same("rows.*.x")} {
		if !errors.Is(Validate(map[string]any{}, Field{Path: "x", Rules: []Rule{r}}), ErrRules) {
			t.Fatal("invalid definition accepted", r.code)
		}
	}
	if !errors.Is(Validate(nil, Field{Path: "x.*.z", Rules: []Rule{RequiredWith("x.*.y.*.id")}}), ErrRules) {
		t.Fatal("unbound reference accepted")
	}
	for _, s := range []string{`{}`, `{"kind":{}}`, `{"kind":[]}`} {
		if err := Validate(json.RawMessage(s), Field{Path: "x", Rules: []Rule{RequiredIf("kind", nil)}}); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.As(Validate(json.RawMessage(`{"kind":null}`), Field{Path: "x", Rules: []Rule{RequiredIf("kind", nil)}}), new(*Errors)) {
		t.Fatal("null was treated as missing")
	}
	if err := Validate(json.RawMessage(`{"groups":[{"enabled":true,"lines":[{},{"id":false}]}]}`), Field{Path: "groups.*.lines.*.id", Rules: []Rule{RequiredIf("groups.*.enabled", true), Integer()}}); !slices.Equal(failures(t, err).Order, []string{"groups.0.lines.0.id", "groups.0.lines.1.id"}) {
		t.Fatal("partial binding")
	}
}

func TestM19ConcurrentForm(t *testing.T) {
	fields := []string{"rows.*.a", "rows.*.b"}
	expected := []any{true}
	form := FormRequest[json.RawMessage]{Authorize: Allow, Fields: []Field{
		{Path: "rows.*.id", Rules: []Rule{RequiredWithAll(fields...), Integer()}},
		{Path: "rows.*.memo", Rules: []Rule{RequiredIf("rows.*.a", expected...), String()}},
	}}
	fields[0] = "changed"
	expected[0] = false
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			input := []string{`{"rows":[{"a":true,"b":false},{"a":false}]}`, `{"rows":[{},{"a":true,"b":0}]}`}[i%2]
			index := []string{"0", "1"}[i%2]
			err := form.Validate(context.Background(), json.RawMessage(input))
			var v *Errors
			if !errors.As(err, &v) || !slices.Equal(v.Order, []string{"rows." + index + ".id", "rows." + index + ".memo"}) || !slices.Equal(v.Fields[v.Order[0]], []string{"required_with_all"}) {
				t.Errorf("shared rule leaked request state: %v", err)
			}
		})
	}
	wg.Wait()
}
