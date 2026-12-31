package aopcompiler

import (
	"strings"
	"testing"
)

func TestPointWovenHelperCalls(t *testing.T) {
	cfg := importConfig(t)
	const extra = `
var saved a.Point
func log(_ context.Context, p a.Point) error { return p.Proceed() }
func write(p a.Point) { defer a.SetValue(p, 2) }
func keep(p a.Point) { saved = p }
var _ = a.Weave(write, a.WithAspect(a.Func(log)))
var _ = a.Weave(keep, a.WithAspect(a.Func(log)))
`
	for _, body := range []string{"write(p)", "keep(p)", "cb := keep; cb(p)"} {
		badSource(t, cfg, strings.Replace(accessSample, "// access", body, 1)+extra, "woven")
	}
}

func TestPointSpecificHelperInstance(t *testing.T) {
	cfg := importConfig(t)
	const extra = `
type Text = string
type reader[T any] struct{}
func (reader[T]) read(p a.Point) { _ = p.Meta() }
func read[T any](p a.Point) { _ = p.Meta() }
func step[T any](p a.Point) { read[T](p) }
func call[T any](cb func()) { cb() }
func with[T any](p a.Point) { call[T](func(){ _ = p.Meta() }) }
func log(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.Weave(read[string], a.WithAspect(a.Func(log)))
var _ = a.Weave(reader[string].read, a.WithAspect(a.Func(log)))
var _ = a.Weave(call[string], a.WithAspect(a.Func(log)))
`
	for _, body := range []string{
		"defer read[int](p)", "defer step[int](p)", "defer reader[int]{}.read(p)",
		"defer reader[int].read(reader[int]{}, p)", "with[int](p)",
	} {
		plans := planSample(t, cfg, strings.Replace(accessSample, "// access", body, 1)+extra)
		if plans[0].hooks[0].dynamic {
			t.Fatalf("%s should keep static slots", body)
		}
	}
	for _, body := range []string{"defer read[Text](p)", "defer step[string](p)", "defer reader[string]{}.read(p)"} {
		badSource(t, cfg, strings.Replace(accessSample, "// access", body, 1)+extra, "cannot defer")
	}
	badSource(t, cfg, strings.Replace(accessSample, "// access", "with[string](p)", 1)+extra, "synchronous")
}
