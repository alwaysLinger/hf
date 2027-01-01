// Package carbonsql maps nullable SQL timestamps to Carbon without changing
// the SQL behavior of carbon.Time.
package carbonsql

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/hyperf/hf/carbon"
)

// NullTime represents a nullable timestamp. Its zero value is SQL NULL.
// A present timestamp must remain nonzero after truncation to microseconds
// and have a UTC year between 1 and 9999. Drivers may impose tighter limits.
type NullTime struct {
	Time  carbon.Time
	Valid bool
}

// Value returns nil for SQL NULL, otherwise a UTC time.Time truncated to
// microseconds. Configure the driver and zone-free columns to use UTC.
func (n NullTime) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	t, err := normalize(n.Time.Time)
	if err != nil {
		return nil, err
	}
	return t.Time, nil
}

// Scan accepts nil, time.Time, or string and []byte containing RFC 3339
// or YYYY-MM-DD HH:MM:SS (assumed UTC). Both text forms allow one to nine
// fractional digits after a dot. A nil source clears the value. Other inputs
// are stored in UTC at microsecond precision. Errors leave n unchanged.
func (n *NullTime) Scan(src any) error {
	if n == nil {
		return errors.New("carbonsql: nil NullTime receiver")
	}
	var t time.Time
	var err error
	switch v := src.(type) {
	case nil:
		*n = NullTime{}
		return nil
	case time.Time:
		t = v
	case string:
		t, err = parse(v)
	case []byte:
		t, err = parse(string(v))
	default:
		return fmt.Errorf("carbonsql: cannot scan %T into NullTime", src)
	}
	if err != nil {
		return err
	}
	value, err := normalize(t)
	if err != nil {
		return err
	}
	*n = NullTime{Time: value, Valid: true}
	return nil
}

func normalize(t time.Time) (carbon.Time, error) {
	value := carbon.New(t.UTC())
	if value.IsZero() || value.Year() < 1 || value.Year() > 9999 {
		return carbon.Time{}, errors.New("carbonsql: zero or out-of-range timestamp")
	}
	return value, nil
}

// time.Parse alone accepts single-digit hours, commas, excess precision
// and offsets such as +24:00. Check the wire format before calendar parsing.
const clock = `[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?`

var timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}( ` + clock + `|T` + clock + `(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9]))$`)

func parse(s string) (time.Time, error) {
	if !timestamp.MatchString(s) {
		return time.Time{}, errors.New("carbonsql: invalid timestamp format")
	}
	if s[10] == ' ' {
		return time.Parse(time.DateTime, s)
	}
	return time.ParseInLocation(time.RFC3339, s, time.UTC)
}
