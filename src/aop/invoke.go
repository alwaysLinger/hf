package aop

import "context"

// GeneratedContext lets a woven package name the continuation parameter
// even when only its imported advice depends directly on context.
type GeneratedContext = context.Context

// Background supplies the initial context to generated context-free wrappers.
func Background() GeneratedContext { return context.Background() }

// PointFrame owns the storage of an Invoke call, including older wrappers.
// Never reuse or pool frames: saved Points must remain expired forever.
type PointFrame struct {
	invocation Invocation
	bindings   bindings
	scope      scope
	state      callState
}

func (f *PointFrame) start(meta *Meta, recv any, written []bool, slots []Slot) *Invocation {
	if meta == nil || !f.invocation.started.CompareAndSwap(false, true) {
		return nil
	}
	c := &f.invocation
	f.state.receiver = recv
	f.scope = scope{meta: meta, state: &f.state}
	f.bindings = bindings{scope: &f.scope, written: written}
	c.bindings, c.slots = &f.bindings, slots
	return c
}

func (f *PointFrame) close() {
	f.invocation.Close()
	f.scope = scope{}
	f.state, f.bindings = callState{}, bindings{}
}

// Keep metadata and its frame in one allocation for callers that pass Meta by value.
type standaloneFrame struct {
	PointFrame
	metadata Meta
}

// Invoke is the generated bridge for error-returning Point advice on a target
// without a leading context.Context parameter.
func Invoke(meta Meta, recv any, written []bool, advice func(Point) error, call func() error, slots ...Slot) error {
	frame := standaloneFrame{metadata: meta}
	return frame.Invoke(&frame.metadata, recv, written, advice, call, slots...)
}

// Invoke uses the generated caller's frame and static metadata.
func (f *PointFrame) Invoke(meta *Meta, recv any, written []bool, advice func(Point) error, call func() error, slots ...Slot) error {
	c := f.start(meta, recv, written, slots)
	if c == nil {
		return ErrExpired
	}
	c.call = call
	defer f.close()
	return c.Finish(advice(c.Point()))
}

// InvokeVoid is the generated bridge for void Point advice on a target without
// a leading context.Context parameter. Any downstream error is preserved.
func InvokeVoid(meta Meta, recv any, written []bool, advice func(Point), call func() error, slots ...Slot) error {
	frame := standaloneFrame{metadata: meta}
	return frame.InvokeVoid(&frame.metadata, recv, written, advice, call, slots...)
}

// InvokeVoid uses the generated caller's frame and static metadata.
func (f *PointFrame) InvokeVoid(meta *Meta, recv any, written []bool, advice func(Point), call func() error, slots ...Slot) error {
	return f.Invoke(meta, recv, written, func(p Point) error {
		advice(p)
		return f.state.pendingErr
	}, call, slots...)
}

// InvokeContext is the generated bridge for error-returning Point advice on a
// target accepting context.Context as its first parameter.
func InvokeContext(ctx context.Context, meta Meta, recv any, written []bool, advice Advice, call func(context.Context) error, slots ...Slot) error {
	frame := standaloneFrame{metadata: meta}
	return frame.InvokeContext(ctx, &frame.metadata, recv, written, advice, call, slots...)
}

// InvokeContext uses the generated caller's frame and static metadata.
func (f *PointFrame) InvokeContext(ctx context.Context, meta *Meta, recv any, written []bool, advice Advice, call func(context.Context) error, slots ...Slot) error {
	c := f.start(meta, recv, written, slots)
	if c == nil {
		return ErrExpired
	}
	f.state.ctx, c.callCtx = ctx, call
	defer f.close()
	return c.Finish(advice(ctx, c.Point()))
}

// InvokeContextVoid is the generated bridge for void Point advice on a target
// accepting context.Context as its first parameter. Any downstream error is preserved.
func InvokeContextVoid(ctx context.Context, meta Meta, recv any, written []bool, advice func(context.Context, Point), call func(context.Context) error, slots ...Slot) error {
	frame := standaloneFrame{metadata: meta}
	return frame.InvokeContextVoid(ctx, &frame.metadata, recv, written, advice, call, slots...)
}

// InvokeContextVoid uses the generated caller's frame and static metadata.
func (f *PointFrame) InvokeContextVoid(ctx context.Context, meta *Meta, recv any, written []bool, advice func(context.Context, Point), call func(context.Context) error, slots ...Slot) error {
	return f.InvokeContext(ctx, meta, recv, written, func(ctx context.Context, p Point) error {
		advice(ctx, p)
		return f.state.pendingErr
	}, call, slots...)
}
