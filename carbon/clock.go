package carbon

import "time"

// Clock reads one instant per call in the selected location.
// The zero Clock uses time.Now and UTC. A shared NowFunc must be safe
// for concurrent use. A zero reading represents a missing time.
// Date boundaries share the missing and disjoint range rules of [Time.DayBounds].
type Clock struct {
	Location *time.Location   // nil selects UTC
	NowFunc  func() time.Time // nil selects time.Now
}

// Now returns the current reading truncated to microseconds.
func (c Clock) Now() Time {
	read := c.NowFunc
	if read == nil {
		read = time.Now
	}
	loc := c.Location
	if loc == nil {
		loc = time.UTC
	}
	return New(read().In(loc))
}

// Today returns the start of the current local date.
func (c Clock) Today() Time {
	start, _ := c.Now().DayBounds()
	return start
}

// Tomorrow returns the start of the next local date.
func (c Clock) Tomorrow() Time {
	_, end := c.Now().DayBounds()
	return end
}

// Yesterday returns the start of the previous local date.
func (c Clock) Yesterday() Time {
	start := c.Today()
	if start.IsZero() {
		return Time{}
	}
	// The last instant before today belongs to the previous observed date,
	// even when a zone change skipped an entire date.
	previous, _ := New(start.Add(-time.Microsecond)).DayBounds()
	return previous
}

// IsToday reports whether t falls on today's date in the clock's location.
func (c Clock) IsToday(t Time) bool { return c.Now().IsSameDay(t) }
