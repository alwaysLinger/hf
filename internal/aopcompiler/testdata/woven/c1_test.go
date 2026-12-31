package sample

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hf/aop"
	"sample/exthelper"
)

func TestC1FastPathHelpersAndAliases(t *testing.T) {
	exthelper.Reset()
	// n=2 -> +3 (addArg) +1 (bothPoints) +1 (addGenericInferred) = 7 -> *2 = 14 -> +100 (addGenericExplicit) = 114.
	got, err := FastHelperTarget(scope(1), 2)
	if err != nil || got != 114 {
		t.Fatalf("FastHelperTarget = (%d, %v), want (114, nil)", got, err)
	}
	wantEvents := []string{"fast:chain:FastHelperTarget", "fast:defer:ok"}
	if ev := exthelper.Events(); !slices.Equal(ev, wantEvents) {
		t.Fatalf("events = %v, want %v", ev, wantEvents)
	}
	// Cross-package aspect calling its own same-package helper.
	if got := CrossPkgFastHelperTarget(5); got != 16 {
		t.Fatalf("CrossPkgFastHelperTarget(5) = %d, want 16", got)
	}
}

func TestC1DynamicFallbackLazyAnnotationsAndMixedLayers(t *testing.T) {
	exthelper.Reset()
	usedAnnCalls.Store(0)
	unusedAnnCalls.Store(0)

	svc := &DynamicSvc{mult: 3}
	// n=1 -> fastOuter +1 (=2) -> dynMiddle +5 (UsedAnn.Factor=5 -> 7) -> body 7+len("ab")=9
	// -> dynMiddle *3 (Scale=3 -> 27) -> fastOuter +1 (=28).
	n, s, err := svc.Compute(scope(1), 1, "ab")
	if err != nil || n != 28 || s != "ab" {
		t.Fatalf("Compute = (%d, %q, %v), want (28, \"ab\", nil)", n, s, err)
	}
	if usedAnnCalls.Load() != 1 {
		t.Fatalf("UsedAnn provider called %d times, want 1 (cached per invocation)", usedAnnCalls.Load())
	}
	if unusedAnnCalls.Load() != 0 {
		t.Fatalf("UnusedAnn provider called %d times, want 0 (lazy evaluation)", unusedAnnCalls.Load())
	}
	wantEvents := []string{
		"layer:fast-outer:before",
		"ext:before:Compute",
		"layer:fast-inner:before",
		"layer:fast-inner:after",
		"ext:after:Compute",
		"ext:defer:ok",
		"layer:fast-outer:after",
	}
	if ev := exthelper.Events(); !slices.Equal(ev, wantEvents) {
		t.Fatalf("mixed-layer order = %v, want %v", ev, wantEvents)
	}

	// Second call invokes UsedAnn provider again (per-invocation, not global) and still skips UnusedAnn.
	if n2, _, err := svc.Compute(scope(1), 2, "x"); err != nil || n2 != 28 {
		t.Fatalf("second Compute = (%d, %v), want (28, nil)", n2, err)
	}
	if usedAnnCalls.Load() != 2 || unusedAnnCalls.Load() != 0 {
		t.Fatalf("after 2 calls: used=%d unused=%d, want 2/0", usedAnnCalls.Load(), unusedAnnCalls.Load())
	}

	// Concurrent -race stress test on mixed fast+dynamic layers with lazy annotations.
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			local := &DynamicSvc{mult: 2}
			got, str, err := local.Compute(scope(1), id, "ok")
			// ((id + 1 + 5 + 2) * 2) + 1 = 2*id + 17
			if err != nil || got != 2*id+17 || str != "ok" {
				t.Errorf("worker %d: got (%d, %q, %v), want (%d, \"ok\", nil)", id, got, str, err, 2*id+17)
			}
		}(i)
	}
	wg.Wait()
	if unusedAnnCalls.Load() != 0 {
		t.Fatalf("concurrent UnusedAnn calls = %d, want 0", unusedAnnCalls.Load())
	}
}

func TestC1DynamicInterfaceFuncVarAndVariableKeys(t *testing.T) {
	if n, s := DynInterfaceTarget(3); n != 50 || s != "hi!" {
		t.Fatalf("DynInterfaceTarget(3) = (%d, %q), want (50, \"hi!\")", n, s)
	}
	if n, s := DynFuncVarTarget(3); n != 60 || s != "yo" {
		t.Fatalf("DynFuncVarTarget(3) = (%d, %q), want (60, \"yo\")", n, s)
	}
}

func TestC1DynamicRetryPanicDeferAndRecover(t *testing.T) {
	dynFinalized.Store(0)
	if got := DynRetryTarget(scope(1), false); got != 2 {
		t.Fatalf("DynRetryTarget(false) = %d, want 2", got)
	}
	if dynFinalized.Load() != 5 {
		t.Fatalf("dynFinalized = %d, want 5 attempts (1, panic 3, defer-panic 5, nil, 2)", dynFinalized.Load())
	}
	// Short-circuit path writes explicit 0 without calling Proceed on the final round.
	dynFinalized.Store(0)
	if got := DynRetryTarget(scope(1), true); got != 0 {
		t.Fatalf("DynRetryTarget(true) = %d, want 0", got)
	}
	if dynFinalized.Load() != 4 {
		t.Fatalf("short-circuit dynFinalized = %d, want 4", dynFinalized.Load())
	}
	// Target defer modifies named result on normal return; cross-package defer observes it.
	exthelper.Reset()
	if got := DeferMutateTarget(5); got != 15 {
		t.Fatalf("DeferMutateTarget(5) = %d, want 15", got)
	}
	if ev := exthelper.Events(); !slices.Equal(ev, []string{"ext:defer:ok"}) {
		t.Fatalf("defer events = %v, want [ext:defer:ok]", ev)
	}
}

func TestC1NoErrorTargetAndRuntimePanics(t *testing.T) {
	// Swallowed inner error returns replaced value.
	if got := NoErrorTarget(true); got != 42 {
		t.Fatalf("NoErrorTarget(true) = %d, want 42", got)
	}
	// Unhandled inner error panics with aop.UnhandledError wrapping errInnerBoom.
	func() {
		defer func() {
			r := recover()
			ue, ok := r.(aop.UnhandledError)
			if !ok || !errors.Is(ue, errInnerBoom) {
				t.Fatalf("expected UnhandledError(errInnerBoom), got %T %v", r, r)
			}
		}()
		_ = NoErrorTarget(false)
		t.Fatal("expected UnhandledError panic")
	}()

	// Point captured in a cross-package helper expires immediately on aspect return.
	exthelper.Reset()
	if got := RuntimeGuardBody(false); got != 11 {
		t.Fatalf("RuntimeGuardBody(false) = %d, want 11", got)
	}
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), "outside aspect invocation") {
				t.Fatalf("expected expired Point panic, got %v", r)
			}
		}()
		_ = exthelper.SavedPoint().Meta()
	}()

	// Reentrant Proceed while inside Proceed panics cleanly.
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), "reentrant point access") {
				t.Fatalf("expected reentrant panic, got %v", r)
			}
		}()
		_ = RuntimeGuardBody(true)
	}()

	// Dynamic helper requesting missing argument or invalid result index panics cleanly at runtime.
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), `missing or incompatible argument "doesNotExist"`) {
				t.Fatalf("expected missing arg panic, got %v", r)
			}
		}()
		_ = DynBadArgTarget(1)
	}()
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), "invalid result index") {
				t.Fatalf("expected invalid result index panic, got %v", r)
			}
		}()
		_ = DynBadResultTarget(1)
	}()
}

func TestC1CrossPkgDynamicListener(t *testing.T) {
	usedAnnCalls.Store(0)
	unusedAnnCalls.Store(0)
	// n=4 + 5 (UsedAnn.Factor) = 9 -> body 9+2 = 11 (function has no receiver, scale=1).
	if got := DynAnnotatedTarget(4); got != 11 {
		t.Fatalf("DynAnnotatedTarget(4) = %d, want 11", got)
	}
	if usedAnnCalls.Load() != 1 || unusedAnnCalls.Load() != 0 {
		t.Fatalf("cross-pkg dynamic listener lazy annotations: used=%d unused=%d, want 1/0", usedAnnCalls.Load(), unusedAnnCalls.Load())
	}
}

func TestC1UnexportedLazyAndMiscTargets(t *testing.T) {
	// Cross-package unexported annotation type via both func() hidden and func(aop.Meta) hidden.
	exthelper.ResetHidden()
	if got := DynHiddenTarget(10); got != 17 {
		t.Fatalf("DynHiddenTarget(10) = %d, want 17", got)
	}
	if got := DynHiddenMetaTarget(10); got != 10+len("DynHiddenMetaTarget") {
		t.Fatalf("DynHiddenMetaTarget(10) = %d, want %d", got, 10+len("DynHiddenMetaTarget"))
	}
	if c1, c2 := exthelper.HiddenCounts(); c1 != 1 || c2 != 1 {
		t.Fatalf("hidden provider counts = (%d, %d), want (1, 1)", c1, c2)
	}

	// Named function types (usedMaker / unusedMetaMaker) work lazily without spelling a.typ.
	usedAnnCalls.Store(0)
	unusedAnnCalls.Store(0)
	if got := DynNamedMakerTarget(2); got != 7 {
		t.Fatalf("DynNamedMakerTarget(2) = %d, want 7", got)
	}
	if usedAnnCalls.Load() != 1 || unusedAnnCalls.Load() != 0 {
		t.Fatalf("named maker counts: used=%d unused=%d, want 1/0", usedAnnCalls.Load(), unusedAnnCalls.Load())
	}

	// Declaration-wide generic target, blank param target, and zero-arg/zero-result target.
	exthelper.Reset()
	if got := DynGenDecl("abc"); got != "abc" {
		t.Fatalf("DynGenDecl(abc) = %q", got)
	}
	if got := DynGenDecl(42); got != 42 {
		t.Fatalf("DynGenDecl(42) = %d", got)
	}
	if got := DynBlank(99, "k"); got != "k-ok" {
		t.Fatalf("DynBlank = %q, want k-ok", got)
	}
	dynEmptyHits.Store(0)
	DynEmpty()
	if dynEmptyHits.Load() != 1 {
		t.Fatalf("DynEmpty hits = %d, want 1", dynEmptyHits.Load())
	}
	want := []string{"gendecl:DynGenDecl", "gendecl:DynGenDecl", "empty:DynEmpty"}
	if ev := exthelper.Events(); !slices.Equal(ev, want) {
		t.Fatalf("misc dynamic events = %v, want %v", ev, want)
	}
}

func TestC1DynamicGenericVariadicAndValueReceiver(t *testing.T) {
	if got := DynGeneric(5); got != 16 {
		t.Fatalf("DynGeneric[int](5) = %d, want 16", got)
	}
	// Unmatched generic type parameter passes through untouched.
	type otherInt int
	if got := DynGeneric(otherInt(5)); got != 6 {
		t.Fatalf("DynGeneric[otherInt](5) = %d, want 6", got)
	}
	if got := DynVariadic(1, 2, 3); got != 106 {
		t.Fatalf("DynVariadic(1,2,3) = %d, want 106", got)
	}
	usedAnnCalls.Store(0)
	unusedAnnCalls.Store(0)
	// ValBox{Base: 3}.Add(2): n=2 + 5 (UsedAnn.Factor) = 7 -> 3+7 = 10 -> *3 (Scale) = 30.
	if got := (ValBox{Base: 3}).Add(2); got != 30 {
		t.Fatalf("ValBox.Add(2) = %d, want 30", got)
	}
	if usedAnnCalls.Load() != 1 || unusedAnnCalls.Load() != 0 {
		t.Fatalf("ValBox lazy annotations: used=%d unused=%d, want 1/0", usedAnnCalls.Load(), unusedAnnCalls.Load())
	}
}

func TestMultiRuleRequire(t *testing.T) {
	// guardedPair(4): addStep(+3, prio=100) -> 7 -> mulStep(*2, prio=50) -> 14.
	if got := guardedPair(4); got != 14 {
		t.Fatalf("guardedPair(4) = %d, want 14", got)
	}
}
