package carbon

import "time"

// AddWeeks shifts t by n calendar weeks in its location, accounting for daylight saving changes.
func (t Time) AddWeeks(n int) Time { return t.addDate(0, 0, 7*n) }

// AddMonths shifts t by n months, normalizing invalid dates as [time.Time.AddDate] does.
func (t Time) AddMonths(n int) Time { return t.addDate(0, n, 0) }

// AddYears shifts t by n years, normalizing February 29 to March 1 in non-leap years.
func (t Time) AddYears(n int) Time { return t.addDate(n, 0, 0) }

// AddMonthsNoOverflow shifts t by n months, clamping the day to the target month's last day.
// For recurring dates, apply each offset to the original date to keep its day as the anchor.
func (t Time) AddMonthsNoOverflow(n int) Time { return t.addClamped(0, n) }

// AddYearsNoOverflow shifts t by n years, clamping February 29 to February 28 in non-leap years.
func (t Time) AddYearsNoOverflow(n int) Time { return t.addClamped(n, 0) }

func (t Time) addClamped(years, months int) Time {
	y, m, d := t.Date()
	// Day zero of the following month gives the Gregorian limit independently of local clock changes.
	last := time.Date(y+years, m+time.Month(months)+1, 0, 0, 0, 0, 0, time.UTC).Day()
	return t.addDate(years, months, min(d, last)-d)
}

func (t Time) addDate(years, months, days int) Time {
	if years == 0 && months == 0 && days == 0 {
		// Keep the original instant when the local time occurs twice.
		return New(t.Time)
	}
	return New(t.AddDate(years, months, days))
}
