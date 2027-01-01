package carbon

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	got, err := Parse("2025-02-01T01:02:03.123456789+08:00")
	if err != nil || got.Format(time.RFC3339Nano) != "2025-02-01T01:02:03.123456+08:00" {
		t.Fatalf("parse: %v, %v", got, err)
	}
	if b, err := json.Marshal(got); err != nil || string(b) != `"2025-01-31T17:02:03.123456Z"` {
		t.Fatalf("wire: %s, %v", b, err)
	}
	zero, err := Parse("0001-01-01T00:00:00Z")
	if err != nil || !zero.IsZero() {
		t.Fatalf("zero: %v, %v", zero, err)
	}
	for _, s := range []string{"", "tomorrow", "2025-02-30T10:00:00Z", "2025-01-01T00:00:00"} {
		var parseErr *time.ParseError
		if got, err := Parse(s); !errors.As(err, &parseErr) || !got.IsZero() {
			t.Errorf("Parse(%q) = %v, %v", s, got, err)
		}
	}
}

func TestParseInLocation(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseInLocation(time.DateTime, "2025-03-08 12:30:00.123456789", loc)
	if err != nil || got.Location() != loc || got.AddDays(1).Format(time.RFC3339Nano) != "2025-03-09T12:30:00.123456-04:00" {
		t.Fatalf("local: %v, %v", got, err)
	}
	// An explicit offset distinguishes the two occurrences of 01:30.
	for _, s := range []string{"2025-11-02T01:30:00-04:00", "2025-11-02T01:30:00-05:00"} {
		if got, err := ParseInLocation(time.RFC3339, s, loc); err != nil || got.Format(time.RFC3339) != s {
			t.Errorf("ParseInLocation(%q) = %v, %v", s, got, err)
		}
	}
	if got, err := ParseInLocation(time.DateOnly, "2025-03-09", nil); err == nil || !got.IsZero() {
		t.Errorf("nil location: %v, %v", got, err)
	}
	if got, err := ParseInLocation(time.DateOnly, "2025-02-29", loc); err == nil || !got.IsZero() {
		t.Errorf("invalid date: %v, %v", got, err)
	}
}

func TestCreateSafe(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	got, err := CreateSafe(2024, time.February, 29, 23, 59, 59, 999999, loc)
	if err != nil || got.Location() != loc || got.Format(time.RFC3339Nano) != "2024-02-29T23:59:59.999999-05:00" {
		t.Fatalf("leap day: %v, %v", got, err)
	}
	for _, tt := range []struct {
		year                                   int
		month                                  time.Month
		day, hour, minute, second, microsecond int
		loc                                    *time.Location
	}{
		{2025, 1, 1, 0, 0, 0, 0, nil},
		{0, 1, 1, 0, 0, 0, 0, loc},
		{10000, 1, 1, 0, 0, 0, 0, loc},
		{2025, 13, 1, 0, 0, 0, 0, loc},
		{2025, 1, 0, 0, 0, 0, 0, loc},
		{2025, 2, 30, 0, 0, 0, 0, loc},
		{2025, 3, 9, 2, 30, 0, 0, loc}, // skipped by DST
		{2025, 1, 1, 24, 0, 0, 0, loc},
		{2025, 1, 1, 0, -1, 0, 0, loc},
		{2025, 1, 1, 0, 0, 60, 0, loc},
		{2025, 1, 1, 0, 0, 0, -1, loc},
		{2025, 1, 1, 0, 0, 0, 1000000, loc},
		{1, 1, 1, 0, 0, 0, 0, time.UTC},    // reserved for null
		{9999, 12, 31, 23, 59, 59, 0, loc}, // UTC year 10000
	} {
		got, err := CreateSafe(tt.year, tt.month, tt.day, tt.hour, tt.minute, tt.second, tt.microsecond, tt.loc)
		if err == nil || !got.IsZero() {
			t.Errorf("CreateSafe(%+v) = %v, %v", tt, got, err)
		}
	}
}

func TestParseFixedOffset(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// A matching system offset must not silently opt into the host's DST rules.
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
	const value = "2025-03-08T12:00:00-05:00"
	fixed, err := Parse(value)
	if err != nil || fixed.AddWeeks(1).Format(time.RFC3339) != "2025-03-15T12:00:00-05:00" {
		t.Fatalf("fixed offset: %v, %v", fixed.AddWeeks(1), err)
	}
	regional, err := ParseInLocation(time.RFC3339, value, loc)
	if err != nil || regional.AddWeeks(1).Format(time.RFC3339) != "2025-03-15T12:00:00-04:00" {
		t.Fatalf("region: %v, %v", regional.AddWeeks(1), err)
	}
}
