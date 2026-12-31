package sample

import (
	"context"
	"errors"
	"sync/atomic"

	a "github.com/hyperf/hf/aop"
	"sample/dynlisten"
	"sample/exthelper"
)

// --- 1. Fast-path same-package helpers, aspect methods, generics, recursion, aliases ---

type fastHelperAspect struct{ delta int }

func (f *fastHelperAspect) Process(ctx context.Context, p a.Point) error {
	q := p
	var r a.Point = q
	_ = p
	f.addArg(r)
	defer f.recordDefer(q)
	samePkgChain1(r)
	bothPoints(p, q)
	mutualRecA(p, 2)
	addGenericInferred(p, 1)
	if err := func(inner a.Point) error { return inner.ProceedContext(ctx) }(r); err != nil {
		return err
	}
	addGenericExplicit[int](p, 100)
	return nil
}

func (f *fastHelperAspect) addArg(p a.Point) {
	a.SetArg(p, "n", a.Arg[int](p, "n")+f.delta)
}

func (*fastHelperAspect) recordDefer(p a.Point) {
	if v, ok := a.Result[int](p); ok && v > 0 {
		exthelper.Record("fast:defer:ok")
	}
}

func samePkgChain1(p a.Point) { samePkgChain2(p) }
func samePkgChain2(p a.Point) { exthelper.Record("fast:chain:" + p.Meta().Method) }

func bothPoints(p1, p2 a.Point) {
	a.SetArg(p1, "n", a.Arg[int](p2, "n")+1)
}

func mutualRecA(p a.Point, depth int) {
	if depth > 0 {
		mutualRecB(p, depth-1)
	}
}

func mutualRecB(p a.Point, depth int) {
	_ = p.Meta()
	if depth > 0 {
		mutualRecA(p, depth-1)
	}
}

func addGenericInferred[T ~int](p a.Point, d T) {
	a.SetArg(p, "n", a.Arg[T](p, "n")+d)
}

func addGenericExplicit[T ~int](p a.Point, d T) {
	if v, ok := a.Result[T](p); ok {
		a.SetResult(p, v+d)
	}
}

func FastHelperTarget(ctx context.Context, n int) (int, error) {
	return n * 2, nil
}

var _ = a.Require(a.Weave(FastHelperTarget, a.WithAspect(&fastHelperAspect{delta: 3})))

// Cross-package aspect calling its own same-package helper stays on fast path.
func CrossPkgFastHelperTarget(n int) int { return n + 1 }

var _ = a.Require(a.Weave(CrossPkgFastHelperTarget, a.WithAspect(exthelper.CrossPkgAspect{})))

// --- 2. Dynamic fallback: cross-package helper, lazy annotations, receiver, mixed layers ---

var (
	usedAnnCalls   atomic.Int64
	unusedAnnCalls atomic.Int64
)

func makeUsedAnn() exthelper.UsedAnn {
	usedAnnCalls.Add(1)
	return exthelper.UsedAnn{Factor: 5}
}

func makeUnusedAnn(_ a.Meta) exthelper.UnusedAnn {
	unusedAnnCalls.Add(1)
	return exthelper.UnusedAnn{Label: "must-not-run"}
}

type DynamicSvc struct{ mult int }

func (s *DynamicSvc) Scale() int { return s.mult }

func (s *DynamicSvc) Compute(ctx context.Context, n int, extra string) (int, string, error) {
	return n + len(extra), extra, nil
}

func fastOuter(_ context.Context, p a.Point) error {
	exthelper.Record("layer:fast-outer:before")
	a.SetArg(p, "n", a.Arg[int](p, "n")+1)
	if err := p.Proceed(); err != nil {
		return err
	}
	v, _ := a.Result[int](p, 0)
	a.SetResult(p, v+1, 0)
	exthelper.Record("layer:fast-outer:after")
	return nil
}

func dynMiddle(_ context.Context, p a.Point) error {
	defer exthelper.DeferRead(p)
	return exthelper.InspectAndScale(p, "n", 0)
}

func fastInner(_ context.Context, p a.Point) error {
	exthelper.Record("layer:fast-inner:before")
	if err := p.Proceed(); err != nil {
		return err
	}
	exthelper.Record("layer:fast-inner:after")
	return nil
}

var _ = a.Require(a.Weave(
	(*DynamicSvc).Compute,
	a.WithAspect(a.Func(fastOuter), a.Func(dynMiddle), a.Func(fastInner)),
	a.WithAnnotation(makeUsedAnn, makeUnusedAnn),
))

// --- 3. Dynamic fallback via interface, func var, struct func field, variable name/index ---

type dynHandler interface{ Run(a.Point) error }
type dynHandlerImpl struct{}

func (dynHandlerImpl) Run(p a.Point) error {
	k := "n"
	a.SetArg(p, k, a.Arg[int](p, k)+2)
	if err := p.Proceed(); err != nil {
		return err
	}
	idx := 1
	s, ok := a.Result[string](p, idx)
	if ok {
		a.SetResult(p, s+"!", idx)
	}
	return nil
}

type callbackAspect struct {
	handler dynHandler
	fn      func(a.Point) error
}

func (c callbackAspect) Process(_ context.Context, p a.Point) error {
	if c.fn != nil {
		return c.fn(p)
	}
	return c.handler.Run(p)
}

func DynInterfaceTarget(n int) (int, string) { return n * 10, "hi" }
func DynFuncVarTarget(n int) (int, string)   { return n * 10, "yo" }

func funcVarStep(p a.Point) error {
	k := "n"
	a.SetArg(p, k, a.Arg[int](p, k)+3)
	return p.Proceed()
}

var _ = a.Require(a.Weave(DynInterfaceTarget, a.WithAspect(callbackAspect{handler: dynHandlerImpl{}})))
var _ = a.Require(a.Weave(DynFuncVarTarget, a.WithAspect(callbackAspect{fn: funcVarStep})))

// --- 4. Dynamic fallback + panic/defer/recover/retry/ProceedContext/short-circuit ---

var dynFinalized atomic.Int64

func DynRetryTarget(ctx context.Context, shortCircuit bool) (res int) {
	defer func() {
		dynFinalized.Add(1)
		if res == 30 {
			res = 50
		}
	}()
	v := ctx.Value(scopeKey{})
	if v == nil {
		return 99
	}
	switch v.(int) {
	case 3:
		res = 30
		panic("boom")
	case 5:
		res = 30
		return res
	default:
		return v.(int)
	}
}

func dynRetryOuter(ctx context.Context, p a.Point) error {
	short := a.Arg[bool](p, "shortCircuit")
	return exthelper.RetryFlow(ctx, p, scopeKey{}, scope(2), []context.Context{scope(3), scope(4), scope(5)}, short)
}

func dynRetryInner(ctx context.Context, p a.Point) error {
	a.SetResult(p, 777)
	if ctx.Value(scopeKey{}) == 4 {
		panic("boom")
	}
	if ctx.Value(scopeKey{}) == 5 {
		defer func() {
			if got, ok := a.Result[int](p); !ok || got != 50 {
				panic("dynamic inner defer missed business defer result")
			}
			panic("boom")
		}()
	}
	return p.Proceed()
}

var _ = a.Require(a.Weave(DynRetryTarget, a.WithAspect(a.Func(dynRetryOuter), a.Func(dynRetryInner))))

// --- 5. Target without error: swallowed error vs UnhandledError panic, plus Close/reentrant panics ---

var errInnerBoom = errors.New("inner boom")

func NoErrorTarget(swallow bool) int { return 7 }

func noErrOuter(_ context.Context, p a.Point) error {
	err := exthelper.Reenter(p)
	if err != nil && a.Arg[bool](p, "swallow") {
		a.SetResult(p, 42)
		return nil
	}
	return err
}

func noErrInner(_ context.Context, p a.Point) error {
	_ = p.Proceed()
	return errInnerBoom
}

var _ = a.Require(a.Weave(NoErrorTarget, a.WithAspect(a.Func(noErrOuter), a.Func(noErrInner))))

// Capture Point across cross-package helper to verify Close() invalidation and reentrant panic.
func runtimeGuardAspect(_ context.Context, p a.Point) error {
	exthelper.CapturePoint(p)
	return p.Proceed()
}

func RuntimeGuardBody(reenter bool) int {
	if reenter {
		_ = exthelper.SavedPoint().Proceed()
	}
	return 11
}

var _ = a.Require(a.Weave(RuntimeGuardBody, a.WithAspect(a.Func(runtimeGuardAspect))))

// --- 6. Dynamic fallback on generic function, exact instance, variadic, value receiver ---

func DynGeneric[T ~int](v T) T { return v + 1 }

func dynGenericAspect(_ context.Context, p a.Point) error {
	k := "v"
	a.SetArg(p, k, a.Arg[int](p, k)+10)
	return p.Proceed()
}

var _ = a.Require(a.Weave(DynGeneric[int], a.WithAspect(a.Func(dynGenericAspect))))

func DynVariadic(nums ...int) int {
	sum := 0
	for _, n := range nums {
		sum += n
	}
	return sum
}

func dynVariadicAspect(_ context.Context, p a.Point) error {
	k := "nums"
	a.SetArg(p, k, append([]int{100}, a.Arg[[]int](p, k)...))
	return p.Proceed()
}

var _ = a.Require(a.Weave(DynVariadic, a.WithAspect(a.Func(dynVariadicAspect))))

type ValBox struct{ Base int }

func (v ValBox) Scale() int    { return v.Base }
func (v ValBox) Add(n int) int { return v.Base + n }

func dynValAspect(_ context.Context, p a.Point) error {
	return exthelper.InspectAndScale(p, "n", 0)
}

var _ = a.Require(a.Weave(ValBox.Add, a.WithAspect(a.Func(dynValAspect)), a.WithAnnotation(makeUsedAnn, makeUnusedAnn)))

// Business defer mutates named result on normal return; outer helper reads it in defer.
func DeferMutateTarget(n int) (out int) {
	defer func() { out += 10 }()
	return n
}

func deferReadAspect(_ context.Context, p a.Point) error {
	defer exthelper.DeferRead(p)
	if err := p.Proceed(); err != nil {
		return err
	}
	got, ok := a.Result[int](p)
	if !ok || got != 15 {
		panic("missed target defer mutation")
	}
	return nil
}

var _ = a.Require(a.Weave(DeferMutateTarget, a.WithAspect(a.Func(deferReadAspect))))

// Cross-package OnAnnotation listener whose implementation uses dynamic fallback.
func DynAnnotatedTarget(n int) int { return n + 2 }

var _ = a.Require(a.Weave(DynAnnotatedTarget, a.WithAnnotation(dynlisten.DynMark{}, makeUsedAnn, makeUnusedAnn)))

// Runtime panic checks for dynamic helpers passing invalid arg name or result index.
func DynBadArgTarget(n int) int    { return n }
func DynBadResultTarget(n int) int { return n }

func dynBadArgAspect(_ context.Context, p a.Point) error    { return exthelper.BadArg(p) }
func dynBadResultAspect(_ context.Context, p a.Point) error { return exthelper.BadResult(p) }

var _ = a.Require(a.Weave(DynBadArgTarget, a.WithAspect(a.Func(dynBadArgAspect))))
var _ = a.Require(a.Weave(DynBadResultTarget, a.WithAspect(a.Func(dynBadResultAspect))))

// Dynamic fallback with cross-package unexported annotation struct + named function type providers.
type usedMaker func() exthelper.UsedAnn
type unusedMetaMaker func(a.Meta) exthelper.UnusedAnn

var (
	namedUsedProvider   usedMaker       = makeUsedAnn
	namedUnusedProvider unusedMetaMaker = makeUnusedAnn
)

func DynHiddenTarget(n int) int     { return n }
func DynHiddenMetaTarget(n int) int { return n }
func DynNamedMakerTarget(n int) int { return n }

func dynHiddenAspect(_ context.Context, p a.Point) error { return exthelper.ReadHidden(p) }
func dynNamedMakerAspect(_ context.Context, p a.Point) error {
	return exthelper.InspectAndScale(p, "n", 0)
}

var _ = a.Require(a.Weave(DynHiddenTarget, a.WithAspect(a.Func(dynHiddenAspect)), a.WithAnnotation(exthelper.MakeHidden)))
var _ = a.Require(a.Weave(DynHiddenMetaTarget, a.WithAspect(a.Func(dynHiddenAspect)), a.WithAnnotation(exthelper.MakeHiddenMeta)))
var _ = a.Require(a.Weave(DynNamedMakerTarget, a.WithAspect(a.Func(dynNamedMakerAspect)), a.WithAnnotation(namedUsedProvider, namedUnusedProvider)))

// Declaration-wide generic target, blank/unnamed param target, and zero-arg/zero-result target.
func DynGenDecl[T any](v T) T { return v }

func dynGenDeclAspect(_ context.Context, p a.Point) error {
	exthelper.Record("gendecl:" + p.Meta().Method)
	return exthelper.Reenter(p)
}

var _ = a.Require(a.Weave(a.Match("DynGenDecl"), a.WithAspect(a.Func(dynGenDeclAspect))))

func DynBlank(_ int, key string) string { return key }

func dynBlankAspect(_ context.Context, p a.Point) error {
	k := "key"
	a.SetArg(p, k, a.Arg[string](p, k)+"-ok")
	return p.Proceed()
}

var _ = a.Require(a.Weave(DynBlank, a.WithAspect(a.Func(dynBlankAspect))))

var dynEmptyHits atomic.Int64

func DynEmpty() { dynEmptyHits.Add(1) }

func dynEmptyAspect(_ context.Context, p a.Point) error {
	exthelper.Record("empty:" + p.Meta().Method)
	return exthelper.Reenter(p)
}

var _ = a.Require(a.Weave(DynEmpty, a.WithAspect(a.Func(dynEmptyAspect))))
