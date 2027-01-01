package carbonsql_test

import (
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/carbonsql"
)

var (
	_ sql.Scanner   = (*carbonsql.NullTime)(nil)
	_ driver.Valuer = carbonsql.NullTime{}
)

func TestNullTimeRoundTrip(t *testing.T) {
	want := time.Date(2025, 1, 31, 17, 2, 3, 123456000, time.UTC)
	input := time.Date(2025, 2, 1, 1, 2, 3, 123456789, time.FixedZone("east", 8*3600))
	for _, src := range []any{
		input, "2025-02-01T01:02:03.123456789+08:00",
		"2025-01-31T12:02:03.123456-05:00", "2025-01-31T17:02:03.123456Z",
		"2025-01-31 17:02:03.123456789", []byte("2025-01-31 17:02:03.123456"),
	} {
		var dst carbonsql.NullTime
		if err := dst.Scan(src); err != nil || !dst.Valid || dst.Time.Time != want {
			t.Fatalf("Scan(%v) = %+v, %v", src, dst, err)
		}
		v, err := driver.DefaultParameterConverter.ConvertValue(dst)
		if err != nil || v != want {
			t.Fatalf("bind %+v: %v, %v", dst, v, err)
		}
		var again carbonsql.NullTime
		if err := again.Scan(v); err != nil || again != dst {
			t.Fatal(again, err)
		}
	}
	// A literal can bypass carbon.New. Normalize at the write boundary too.
	n := carbonsql.NullTime{Time: carbon.Time{Time: input}, Valid: true}
	if v, err := n.Value(); err != nil || v != want {
		t.Fatal(v, err)
	}
	n.Valid = false
	if v, err := n.Value(); err != nil || v != nil {
		t.Fatal(v, err)
	}
	n.Valid = true
	if err := n.Scan(nil); err != nil || n != (carbonsql.NullTime{}) {
		t.Fatal(n, err)
	}
	for _, src := range []string{"2024-02-29 23:59:59", "2024-02-29T23:59:59Z"} {
		if err := n.Scan(src); err != nil || !n.Valid || n.Time.Time != time.Date(2024, 2, 29, 23, 59, 59, 0, time.UTC) {
			t.Fatal(src, n, err)
		}
	}
}

func TestNullTimeInvalid(t *testing.T) {
	base := carbonsql.NullTime{Time: carbon.New(time.Unix(1, 0)), Valid: true}
	n := base
	for _, src := range []any{
		int64(0), false, []byte(nil), []byte("bad"), "", "NULL", "2025-02-29 00:00:00",
		"2024-01-01", "0000-00-00 00:00:00", "0001-01-01 00:00:00.000000999",
		"2024-01-01T00:00:00", "2024-01-01T00:00:00+24:00", "2024-01-01T00:00:00-00:60",
		"2024-01-01T0:00:00Z", "2024-01-01 00:00:00,1", "2024-01-01 00:00:00.1234567890",
		"2024-01-01 00:00:00Z", "9999-12-31T23:00:00-02:00", "0001-01-01T00:00:00+01:00",
		time.Time{}, time.Time{}.Add(999 * time.Nanosecond), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		if err := n.Scan(src); err == nil || n != base {
			t.Fatalf("Scan(%v) changed receiver or succeeded: %+v, %v", src, n, err)
		}
		if tm, ok := src.(time.Time); ok {
			bad := carbonsql.NullTime{Time: carbon.Time{Time: tm}, Valid: true}
			if v, err := bad.Value(); err == nil || v != nil {
				t.Fatalf("Value(%v) = %v, %v", tm, v, err)
			}
		}
	}
	var p *carbonsql.NullTime
	if err := p.Scan(nil); err == nil {
		t.Fatal("nil receiver accepted")
	}
}

func TestPlainTimeSQLContract(t *testing.T) {
	var c carbon.Time
	if _, ok := any(&c).(sql.Scanner); ok {
		t.Fatal("unexpected implicit SQL scan")
	}
	if _, err := driver.DefaultParameterConverter.ConvertValue(c); err == nil {
		t.Fatal("plain Carbon became an implicit SQL parameter")
	}
	if v, err := driver.DefaultParameterConverter.ConvertValue(c.Time); err != nil || v != (time.Time{}) {
		t.Fatal("explicit Go zero must remain a non-NULL parameter", v, err)
	}
}
