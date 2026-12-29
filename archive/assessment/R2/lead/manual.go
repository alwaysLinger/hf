package lead

import "context"

// Manual is the hand-wired baseline. Both wrappers use the same Intercept.
func Manual(st *Store) Service { return &manual{next: NewCore(st)} }

type manual struct{ next Service }

func (m *manual) Submit(ctx context.Context, in Input) (Output, error) {
	return Intercept(ctx, in, m.next.Submit)
}
