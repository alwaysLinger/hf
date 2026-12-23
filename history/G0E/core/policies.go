package core

import "context"

//hf:wrap 10
func Audit(e *Env) Middleware {
	return func(next Action) Action {
		return func(c context.Context, in Input) (out Result, err error) {
			e.Note(c, "enter")
			defer func() {
				result := "ok"
				if err != nil {
					result = "error"
				}
				e.Note(c, "audit:"+result)
			}()
			return next(c, in)
		}
	}
}

//hf:wrap 20
func Rescue(e *Env) Middleware {
	return func(next Action) Action {
		return func(c context.Context, in Input) (out Result, err error) {
			defer func() {
				if recover() != nil {
					e.Note(c, "recover")
					out = Result{}
					err = ErrPanic
				}
			}()
			return next(c, in)
		}
	}
}

//hf:wrap 30
func Validate(e *Env) Middleware {
	return func(next Action) Action {
		return func(c context.Context, in Input) (Result, error) {
			e.Note(c, "validate")
			if err := c.Err(); err != nil {
				return Result{}, err
			}
			if in.ID == "" {
				return Result{}, ErrInvalid
			}
			return next(c, in)
		}
	}
}

//hf:listener 10
func Index(e *Env) Listener {
	return func(c context.Context, v Result) (bool, error) {
		e.Note(c, "index:"+v.Operation)
		if e.ObserverError {
			return false, ErrObserver
		}
		return e.Stop, nil
	}
}

//hf:listener 30
func Notify(e *Env) Listener {
	return func(c context.Context, v Result) (bool, error) { e.Note(c, "notify:"+v.Operation); return false, nil }
}
