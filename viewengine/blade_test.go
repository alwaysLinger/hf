package viewengine

import "testing"

func TestBladeIncludes(t *testing.T) {
	r, err := Blade(map[string]string{
		"notice":    `@if ($active)@include('part.user')@else blocked @endif`,
		"part.user": `<b>{{ $name }}</b>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for active, want := range map[bool]string{true: "<b>&lt;name&gt;</b>", false: " blocked "} {
		got, err := r.Render("notice", map[string]any{"name": "<name>", "active": active})
		if got != want || err != nil {
			t.Fatal(got, err)
		}
	}
}

func TestUnsupportedBlade(t *testing.T) {
	for _, input := range []string{`@php foo @endphp`, `{!! $raw !!}`, `<?php echo 1; ?>`, `<x-card/>`, `@custom('a')`, `{{ $order->name }}`, `@if($bad)`, `@slot('name')`, `{{.Go}}`} {
		if _, err := Blade(map[string]string{"test": input}); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
