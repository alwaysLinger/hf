package carbon

import (
	"errors"
	"time"
)

// WorkCalendar selects local dates in the start time's location.
// The zero value counts Monday through Friday. Date labels skipped by
// a zone change consume the scan budget but are never workdays.
type WorkCalendar struct {
	// IsWorkday replaces the weekday rule, including weekends and holidays.
	// It receives the first instant of each observed date.
	IsWorkday func(Time) bool
	// MaxDays bounds the number of calendar dates examined per call.
	// Zero selects 3660. Negative values are invalid.
	MaxDays int
}

func (c WorkCalendar) limit() int {
	if c.MaxDays == 0 {
		return 3660
	}
	return c.MaxDays
}

var errWorkdayLimit = errors.New("carbon: invalid or exhausted work calendar scan limit")

// Add moves n workdays in either direction, excluding start. Zero keeps start.
// The target must exist at the original local clock time. Invalid dates,
// missing times and exhausted scans return a zero Time and an error.
func (c WorkCalendar) Add(start Time, n int) (Time, error) {
	day, err := civilDate(start)
	if err != nil {
		return Time{}, err
	}
	limit := c.limit()
	if limit < 0 || n > limit || n < -limit {
		return Time{}, errWorkdayLimit
	}
	if n == 0 {
		return start, nil
	}
	step := 1
	if n < 0 {
		step = -1
	}
	for range limit {
		day = day.AddDate(0, 0, step)
		ok, err := c.accepts(day, start.Location())
		if err != nil {
			return Time{}, err
		}
		if !ok {
			continue
		}
		n -= step
		if n == 0 {
			y, m, d := day.Date()
			h, min, s := start.Clock()
			return CreateSafe(y, m, d, h, min, s, start.Nanosecond()/1000, start.Location())
		}
	}
	return Time{}, errWorkdayLimit
}

// Count counts workdays from the earlier local date (inclusive) to the
// later one (exclusive), negating the result for a reversed range.
// Invalid inputs or insufficient scan budget return zero and an error.
func (c WorkCalendar) Count(start, end Time) (int, error) {
	day, days, err := civilSpan(start, end)
	if err != nil {
		return 0, err
	}
	limit := c.limit()
	if limit < 0 || days > limit || days < -limit {
		return 0, errWorkdayLimit
	}
	sign := 1
	if days < 0 {
		day = day.AddDate(0, 0, days)
		days, sign = -days, -1
	}
	total := 0
	for range days {
		ok, err := c.accepts(day, start.Location())
		if err != nil {
			return 0, err
		}
		if ok {
			total += sign
		}
		day = day.AddDate(0, 0, 1)
	}
	return total, nil
}

// day is a Gregorian date encoded at UTC midnight. Walking these labels avoids
// drifting the clock or stalling when an entire local date was skipped.
func (c WorkCalendar) accepts(day time.Time, loc *time.Location) (bool, error) {
	y, m, d := day.Date()
	if y < 1 || y > 9999 {
		return false, errors.New("carbon: workday outside years 1 through 9999")
	}
	first := dayStart(y, m, d, loc)
	if first.IsZero() || dayStart(y, m, d+1, loc).IsZero() {
		return false, errors.New("carbon: missing or discontinuous workday boundary")
	}
	if fy, fm, fd := first.Date(); fy != y || fm != m || fd != d {
		return false, nil
	}
	if c.IsWorkday != nil {
		return c.IsWorkday(first), nil
	}
	return !first.IsWeekend(), nil
}
