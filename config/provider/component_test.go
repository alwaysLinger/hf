package provider_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hyperf/hf/config/provider"
)

func TestM20ComponentMerge(t *testing.T) {
	type props = map[string]any
	first := props{"label": "first", "steps": []any{"a"}, "nested": props{"x": 1}, "nil": nil}
	items := []provider.Component{
		{Name: "defaults", Load: func(context.Context) (props, error) { return props{"global": true}, nil }},
		{Name: "first", Path: "m20.orders", Load: func(context.Context) (props, error) { return first, nil }},
		{Name: "second", Path: "m20.orders", Load: func(context.Context) (props, error) {
			return props{"label": "second", "steps": []any{"b"}, "nested": props{"y": 2}}, nil
		}},
	}
	got, err := provider.AssembleContext(t.Context(), items...)
	if err != nil {
		t.Fatal(err)
	}
	first["steps"].([]any)[0] = "edited"
	first["nested"].(props)["x"] = 42
	want := props{"global": true, "m20": props{"orders": props{
		"label": []any{"first", "second"}, "steps": []any{"a", "b"}, "nested": props{"x": 1, "y": 2}, "nil": nil,
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged %#v", got)
	}
	t.Log("M20 components: root, mounted defaults, recursive merge and snapshot passed")
}

func TestM20ComponentAbort(t *testing.T) {
	type props = map[string]any
	calls := 0
	load := func(context.Context) (props, error) { calls++; return props{"ok": true}, nil }
	first := provider.Component{Name: "first", Load: load}
	fail := func(ctx context.Context, items ...provider.Component) error {
		t.Helper()
		got, err := provider.AssembleContext(ctx, items...)
		if err == nil || got != nil || strings.Contains(err.Error(), "password") {
			t.Fatalf("partial or unsafe result %v %v", got, err)
		}
		return err
	}
	fail(nil, first)
	for _, c := range []provider.Component{first, {Name: "  ", Load: load}, {Name: "missing"}} {
		fail(t.Context(), first, c)
	}
	for _, path := range []string{".a", "a.", "a..b", "a.1", "a.b-c", "listeners", "dependencies.cache", strings.Repeat("a.", 32) + "b"} {
		fail(t.Context(), first, provider.Component{Name: "bad", Path: path, Load: load})
	}
	if calls != 0 {
		t.Fatalf("%d providers ran before preflight", calls)
	}
	secret := errors.New("password")
	for i, fn := range []func(context.Context) (props, error){
		func(context.Context) (props, error) { return props{"partial": true}, secret },
		func(context.Context) (props, error) { panic("password") },
		func(context.Context) (props, error) { return props{"commands": []any{"a"}}, nil },
		func(context.Context) (props, error) { return props{"bad": make(chan int)}, nil },
	} {
		err := fail(t.Context(), first, provider.Component{Name: "broken", Load: fn}, provider.Component{Name: "late", Load: load})
		if calls != i+1 || !strings.Contains(err.Error(), "broken") || i == 0 && !errors.Is(err, secret) {
			t.Fatal(calls, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := fail(ctx, provider.Component{Name: "cancel", Load: func(c context.Context) (props, error) {
		if ctx != c {
			t.Fatal("lost context")
		}
		cancel()
		return nil, nil
	}}, first)
	if !errors.Is(err, context.Canceled) || calls != 4 {
		t.Fatal(err, calls)
	}
	t.Log("M20 components: preflight, cause, panic, shape and cancellation rejected atomically")
}

func TestProviderMountPolicy(t *testing.T) {
	deep := strings.Repeat("a.", 31) + "leaf_1"
	for _, path := range []string{deep, strings.Repeat("x", 181), "http.addr", "shutdown", "hf_deployment.files", "app.dependencies"} {
		if !provider.ValidMount(path) {
			t.Errorf("rejected provider mount %q", path)
		}
	}
	for _, path := range []string{"", deep + ".x", "app.bad__key", "app..mail", "app.2x", "app.name_", "app.Name"} {
		if provider.ValidMount(path) {
			t.Errorf("accepted provider mount %q", path)
		}
	}
	for _, root := range []string{"dependencies", "listeners", "commands", "aspects", "annotations", "publish"} {
		if provider.ValidMount(root) || provider.ValidMount(root+".job") || !provider.ValidMount("app."+root) {
			t.Errorf("executable keys must only be reserved at the root: %q", root)
		}
	}
}

func TestProviderMountPreflightAndOverlap(t *testing.T) {
	calls := 0
	load := func(context.Context) (map[string]any, error) {
		calls++
		return map[string]any{"n": calls}, nil
	}
	parent := provider.Component{Name: "parent", Path: "app", Load: load}
	child := provider.Component{Name: "child", Path: "app.mail", Load: load}
	for _, tc := range []struct{ name, want string }{
		{"parent", "provider: duplicate component parent"},
		{"child", "child: invalid config path"},
	} {
		bad := provider.Component{Name: tc.name, Path: "commands.job", Load: load}
		got, err := provider.AssembleContext(t.Context(), parent, bad)
		if err == nil || err.Error() != tc.want || got != nil || calls != 0 {
			t.Fatalf("preflight: calls=%d result=%v err=%v, want %s", calls, got, err, tc.want)
		}
	}
	got, err := provider.AssembleContext(t.Context(), parent, child)
	want := map[string]any{"app": map[string]any{"n": 1, "mail": map[string]any{"n": 2}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("overlapping provider mounts: got %v err=%v", got, err)
	}
}
