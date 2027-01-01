package carbon

import "errors"

// Interval is a nonzero calendar step. All nonzero fields must have the
// same sign. For a fixed elapsed time, use time.Duration instead.
type Interval struct {
	Years, Months, Days int
}

// AddTo combines years and months, clamps the original day once in the
// target month, then adds local calendar days. Clock changes follow Go's
// AddDate rules. Input and result must be present and in years 1 through 9999.
// A step that fails to move in the requested direction returns an error.
func (i Interval) AddTo(t Time) (Time, error) { return i.at(t, 1) }

// Maximum distances between January 1 of year 1 and December 31 of year 9999.
const (
	maxIntervalMonths = 9999*12 - 1
	maxIntervalDays   = 3652058
)

var errIntervalStalled = errors.New("carbon: calendar step did not advance in the requested direction")
var errIntervalRange = errors.New("carbon: interval outside supported calendar range")

func (i Interval) direction() (int, error) {
	positive := i.Years > 0 || i.Months > 0 || i.Days > 0
	negative := i.Years < 0 || i.Months < 0 || i.Days < 0
	if positive == negative {
		return 0, errors.New("carbon: interval must be nonzero and have a single direction")
	}
	if i.Years < -9998 || i.Years > 9998 ||
		i.Months < -maxIntervalMonths || i.Months > maxIntervalMonths ||
		i.Days < -maxIntervalDays || i.Days > maxIntervalDays {
		return 0, errIntervalRange
	}
	sign := 1
	if negative {
		sign = -1
	}
	if (i.Years*12+i.Months)*sign > maxIntervalMonths {
		return 0, errIntervalRange
	}
	return sign, nil
}

// at applies n steps directly to the original anchor without accumulating
// month-end clamping. Bound each component before scaling, even on 32-bit Go.
func (i Interval) at(t Time, n int) (Time, error) {
	sign, err := i.direction()
	if err != nil {
		return Time{}, err
	}
	if _, err := civilDate(t); err != nil {
		return Time{}, err
	}
	origin := t.Time
	months := i.Years*12 + i.Months
	if n < 1 || months*sign > maxIntervalMonths/n || i.Days*sign > maxIntervalDays/n {
		return Time{}, errIntervalRange
	}
	if months != 0 {
		t = t.AddMonthsNoOverflow(months * n)
	}
	if i.Days != 0 {
		t = t.AddDays(i.Days * n)
	}
	if _, err := civilDate(t); err != nil {
		return Time{}, err
	}
	if t.Compare(origin) != sign {
		return Time{}, errIntervalStalled
	}
	return t, nil
}
