package aop

// AnnotationSpec associates a named Go type with static advice.
type AnnotationSpec[A any] struct{}

// Annotate defines a package-level annotation specification.
func Annotate[A any](hooks ...Hook) AnnotationSpec[A] { return AnnotationSpec[A]{} }

// With attaches a value evaluated at package initialization.
func (AnnotationSpec[A]) With(value A) Hook { return Hook{} }

// WithFunc attaches a provider evaluated at invocation time.
func (AnnotationSpec[A]) WithFunc(fn func() A) Hook { return Hook{} }

// WithMetaFunc attaches a provider that receives target metadata.
func (AnnotationSpec[A]) WithMetaFunc(fn func(Meta) A) Hook { return Hook{} }

// Tag adds metadata without adding advice.
func Tag[A any](value A) Hook { return Hook{} }

type annotation[A any] struct{ value A }

// Ann supplies a typed metadata slot to a generated invocation.
func Ann[A any](value A) Slot { return Slot{index: -2, ptr: annotation[A]{value}} }

// Annotation returns the matching annotation while p is live.
func Annotation[A any, P anyPoint](point P) (A, bool) {
	p := pointOf(point)
	if p.live() {
		for _, s := range p.c.slots {
			if a, ok := s.ptr.(annotation[A]); ok {
				return a.value, true
			}
		}
	}
	var zero A
	return zero, false
}
