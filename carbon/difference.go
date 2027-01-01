package carbon

import (
	"errors"
	"time"
)

// civilDate encodes the local calendar label at UTC midnight, independent of
// zone changes. The label for January 1 of year 1 may itself be a zero time.
func civilDate(t Time) (time.Time, error) {
	y, m, d := t.Date()
	if t.IsZero() || y < 1 || y > 9999 {
		return time.Time{}, errors.New("carbon: expected a nonzero time in years 1 through 9999")
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
}

// CalendarDaysUntil returns the signed difference in Gregorian dates from t
// to end in t's location, including skipped dates. Missing times and dates
// outside years 1 through 9999 are invalid. For elapsed time use end.Sub(t.Time).
func (t Time) CalendarDaysUntil(end Time) (int, error) {
	_, days, err := civilSpan(t, end)
	return days, err
}

// civilSpan returns the first date label and the signed number of labels to end.
func civilSpan(start, end Time) (time.Time, int, error) {
	a, err := civilDate(start)
	if err != nil {
		return time.Time{}, 0, err
	}
	b, err := civilDate(Time{end.In(start.Location())})
	if err != nil {
		return time.Time{}, 0, err
	}
	// UTC midnights are exact multiples of a day, even across spans too
	// large for time.Duration.
	return a, int((b.Unix() - a.Unix()) / 86400), nil
}

// FullMonthsUntil returns signed whole months from t to end in t's location.
// It applies [Time.AddMonthsNoOverflow] to the earlier instant and discards
// any partial month. Input limits match [Time.CalendarDaysUntil].
func (t Time) FullMonthsUntil(end Time) (int, error) {
	end = Time{end.In(t.Location())}
	if _, err := civilDate(t); err != nil {
		return 0, err
	}
	if _, err := civilDate(end); err != nil {
		return 0, err
	}
	sign := 1
	if end.Before(t.Time) {
		t, end = end, t
		sign = -1
	}
	months := max(0, (end.Year()-t.Year())*12+int(end.Month()-t.Month()))
	if months > 0 && t.AddMonthsNoOverflow(months).After(end.Time) {
		months--
	} else if !t.AddMonthsNoOverflow(months + 1).After(end.Time) {
		// A rollback across midnight can move end into the previous month
		// after the next month's anchor has already been reached.
		months++
	}
	return sign * months, nil
}
