package carbon

import (
	"errors"
	"time"
)

// DayBounds returns the half-open local day [start, end) containing t.
// All calendar bounds return two zero times if t or either endpoint is
// missing, or a historical rollback splits the period into disjoint ranges.
func (t Time) DayBounds() (start, end Time) { return t.dayBounds(0, 1) }

// WeekBounds returns the half-open local week [start, end) containing t.
// first must be a weekday from time.Sunday through time.Saturday.
func (t Time) WeekBounds(first time.Weekday) (start, end Time, err error) {
	if first < time.Sunday || first > time.Saturday {
		return Time{}, Time{}, errors.New("carbon: weekday out of range")
	}
	back := (int(t.Weekday()) - int(first) + 7) % 7
	start, end = t.dayBounds(back, 7)
	return start, end, nil
}

func (t Time) dayBounds(back, days int) (start, end Time) {
	if t.IsZero() {
		return Time{}, Time{}
	}
	y, m, d := t.Date()
	loc := t.Location()
	return calendarBounds(dayStart(y, m, d-back, loc), dayStart(y, m, d-back+days, loc))
}

// MonthBounds returns the half-open local month [start, end) containing t.
func (t Time) MonthBounds() (start, end Time) { return t.monthBounds(1) }

// QuarterBounds returns the half-open local calendar quarter [start, end) containing t.
func (t Time) QuarterBounds() (start, end Time) { return t.monthBounds(3) }

// YearBounds returns the half-open local calendar year [start, end) containing t.
func (t Time) YearBounds() (start, end Time) { return t.monthBounds(12) }

func (t Time) monthBounds(months int) (start, end Time) {
	if t.IsZero() {
		return Time{}, Time{}
	}
	y, m, _ := t.Date()
	first := m - (m-1)%time.Month(months)
	loc := t.Location()
	return calendarBounds(dayStart(y, first, 1, loc), dayStart(y, first+time.Month(months), 1, loc))
}

func calendarBounds(start, end Time) (Time, Time) {
	if start.IsZero() || end.IsZero() {
		return Time{}, Time{}
	}
	return start, end
}

// dayStart finds the first occurrence of midnight, or the first valid instant
// after a skipped midnight. UTC normalizes the date independently of local gaps.
func dayStart(year int, month time.Month, day int, loc *time.Location) Time {
	wall := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	// Start before any IANA local midnight and try the offsets in chronological order.
	probe := wall.Add(-24 * time.Hour).In(loc)
	var start time.Time
	for {
		from, until := probe.ZoneBounds()
		_, offset := probe.Zone()
		midnight := wall.Add(-time.Duration(offset) * time.Second).In(loc)
		if !start.IsZero() {
			// A later transition back across this date makes a single
			// half-open interval unsafe for queries on either side.
			if probe.Before(midnight) {
				return Time{}
			}
		} else if until.IsZero() || midnight.Before(until) || !until.After(probe) {
			start = midnight
			if !from.IsZero() && start.Before(from) {
				start = from
			}
		}
		if !until.After(probe) || until.IsZero() || !until.Before(wall.Add(24*time.Hour)) {
			return New(start)
		}
		probe = until
	}
}
