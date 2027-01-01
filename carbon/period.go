package carbon

import (
	"errors"
	"iter"
)

// Period walks a finite calendar range in Start's location. Both endpoints
// are required and included by default. End is compared as an instant.
type Period struct {
	Start, End               Time
	Step                     Interval
	ExcludeStart, ExcludeEnd bool
	// Cumulative applies each step to the previous candidate instead of
	// applying multiples of Step to Start. Filtering never shifts the anchor.
	Cumulative bool
	// Limit caps the number of accepted dates. Zero uses only End.
	Limit int
	// Filter selects candidates after endpoint exclusions. Nil accepts all.
	Filter func(Time) bool
}

// Dates returns a lazy, reusable sequence. Invalid input, an out-of-range
// step or a stalled calendar emits a zero Time and an error once, then stops.
// Breaking the loop stops before the next step or filter call.
func (p Period) Dates() iter.Seq2[Time, error] {
	return func(yield func(Time, error) bool) {
		direction, err := p.validate()
		if err != nil {
			yield(Time{}, err)
			return
		}
		current := p.Start
		accepted := 0
		for n := 1; ; n++ {
			cmp := current.Compare(p.End.Time)
			if cmp == direction || (cmp == 0 && p.ExcludeEnd) {
				return
			}
			if (n > 1 || !p.ExcludeStart) && (p.Filter == nil || p.Filter(current)) {
				accepted++
				if !yield(current, nil) || accepted == p.Limit {
					return
				}
			}
			if cmp == 0 {
				return
			}
			anchor, multiple := p.Start, n
			if p.Cumulative {
				anchor, multiple = current, 1
			}
			next, err := p.Step.at(anchor, multiple)
			if err != nil {
				yield(Time{}, err)
				return
			}
			if next.Compare(current.Time) != direction {
				yield(Time{}, errIntervalStalled)
				return
			}
			current = next
		}
	}
}

func (p Period) validate() (int, error) {
	if p.Limit < 0 {
		return 0, errors.New("carbon: period limit cannot be negative")
	}
	if _, _, err := civilSpan(p.Start, p.End); err != nil {
		return 0, err
	}
	dir, err := p.Step.direction()
	if err != nil {
		return 0, err
	}
	if p.Start.Compare(p.End.Time) == dir {
		return 0, errors.New("carbon: interval points away from period end")
	}
	return dir, nil
}
