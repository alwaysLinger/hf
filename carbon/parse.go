package carbon

import (
	"errors"
	"time"
)

// Parse parses value using Go's time.RFC3339 layout, truncating to microseconds.
// Numeric offsets remain fixed regardless of the host time zone.
func Parse(value string) (Time, error) {
	return ParseInLocation(time.RFC3339, value, time.UTC)
}

// ParseInLocation uses time.ParseInLocation with a non-nil location.
// Use CreateSafe to reject local times skipped by a clock change.
func ParseInLocation(layout, value string, loc *time.Location) (Time, error) {
	if loc == nil {
		return Time{}, errors.New("carbon: nil location")
	}
	t, err := time.ParseInLocation(layout, value, loc)
	if err != nil {
		return Time{}, err
	}
	return New(t), nil
}

// CreateSafe constructs a local date in years 1 through 9999 without normalizing
// invalid fields or skipped wall times. Repeated times follow time.Date.
// The result must be representable as a non-null HF JSON timestamp.
func CreateSafe(year int, month time.Month, day, hour, minute, second, microsecond int, loc *time.Location) (Time, error) {
	if loc == nil {
		return Time{}, errors.New("carbon: nil location")
	}
	if year < 1 || year > 9999 || month < time.January || month > time.December || day < 1 || day > 31 ||
		hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 ||
		microsecond < 0 || microsecond >= 1_000_000 {
		return Time{}, errors.New("carbon: date or time field out of range")
	}
	t := time.Date(year, month, day, hour, minute, second, microsecond*1000, loc)
	y, m, d := t.Date()
	h, min, s := t.Clock()
	if y != year || m != month || d != day || h != hour || min != minute || s != second {
		return Time{}, errors.New("carbon: nonexistent local date or time")
	}
	if utcYear := t.UTC().Year(); t.IsZero() || utcYear < 0 || utcYear > 9999 {
		return Time{}, errors.New("carbon: time cannot be encoded as a non-null JSON timestamp")
	}
	return New(t), nil
}
