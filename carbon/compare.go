package carbon

import "time"

// IsSameDay reports whether both times are present and share a date in t's
// location. Swapping the receiver and argument can change the result.
func (t Time) IsSameDay(other Time) bool {
	if t.IsZero() || other.IsZero() {
		return false
	}
	y, m, d := t.Date()
	oy, om, od := other.In(t.Location()).Date()
	return y == oy && m == om && d == od
}

// IsWeekend reports whether t falls on a local Saturday or Sunday.
func (t Time) IsWeekend() bool {
	weekday := t.Weekday()
	return !t.IsZero() && (weekday == time.Saturday || weekday == time.Sunday)
}

// IsLeapYear reports whether t falls in a Gregorian leap year in its location.
func (t Time) IsLeapYear() bool {
	year := t.Year()
	return !t.IsZero() && year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

// InRange compares instants in the half-open interval [start, end).
// A missing time or an empty or reversed interval always returns false.
func (t Time) InRange(start, end Time) bool {
	return !t.IsZero() && !start.IsZero() && !end.IsZero() &&
		!t.Before(start.Time) && t.Before(end.Time)
}

// ToDateString returns the local date in time.DateOnly format, or "" for a zero Time.
func (t Time) ToDateString() string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

// ToDateTimeString returns the local time in time.DateTime format, or "" for a zero Time.
func (t Time) ToDateTimeString() string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateTime)
}
