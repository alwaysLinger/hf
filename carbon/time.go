// Package carbon preserves Hyperf's UTC microsecond JSON format.
// A zero Time represents an absent value. Calendar arithmetic returns a new Time.
package carbon

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

type Time struct{ time.Time }

func New(t time.Time) Time { return Time{t.Truncate(time.Microsecond)} }

func (t Time) AddDays(n int) Time { return New(t.AddDate(0, 0, n)) }

func (t Time) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	u := t.UTC()
	if u.Year() < 0 || u.Year() > 9999 {
		return nil, errors.New("carbon: year outside RFC3339 range")
	}
	return json.Marshal(u.Format("2006-01-02T15:04:05.000000Z"))
}

func (t *Time) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*t = Time{}
		return nil
	}
	var parsed time.Time
	if err := parsed.UnmarshalJSON(data); err != nil {
		return err
	}
	*t = New(parsed)
	return nil
}
