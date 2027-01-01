package carbon

import (
	"testing"
	"time"
)

func TestClockReadsOnce(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2025, 3, 10, 3, 30, 0, 123456789, time.UTC)
	reads := 0
	c := Clock{Location: ny, NowFunc: func() time.Time {
		reads++
		return instant
	}}
	for _, tc := range []struct {
		name string
		call func() Time
		want string
	}{
		{"now", c.Now, "2025-03-09T23:30:00.123456-04:00"},
		{"yesterday", c.Yesterday, "2025-03-08T00:00:00-05:00"},
		{"today", c.Today, "2025-03-09T00:00:00-05:00"},
		{"tomorrow", c.Tomorrow, "2025-03-10T00:00:00-04:00"},
	} {
		reads = 0
		if got := tc.call(); reads != 1 || got.Location() != ny || got.Format(time.RFC3339Nano) != tc.want {
			t.Errorf("%s: %v, reads %d", tc.name, got, reads)
		}
	}
	reads = 0
	if !c.IsToday(New(instant)) || reads != 1 {
		t.Fatalf("IsToday did not use one reading in New York: %d", reads)
	}
	if c.IsToday(Time{}) || c.IsToday(c.Tomorrow()) {
		t.Fatal("empty time or next day counted as today")
	}
}

func TestClockDefaultsAndMissingTime(t *testing.T) {
	if got := (Clock{}).Now(); got.IsZero() || got.Location() != time.UTC {
		t.Fatalf("zero clock: %v", got)
	}
	zero := Clock{NowFunc: func() time.Time { return time.Time{} }}
	if !zero.Now().IsZero() || !zero.Yesterday().IsZero() || !zero.Today().IsZero() || !zero.Tomorrow().IsZero() || zero.IsToday(Time{}) {
		t.Fatal("missing time became a date")
	}
}

func TestClockIsolation(t *testing.T) {
	instant := time.Date(2025, 12, 31, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		loc  *time.Location
		now  time.Time
		want string
	}{
		{"UTC", nil, instant, "2025-12-31"},
		{"Nepal", time.FixedZone("NPT", 5*3600+45*60), instant.Add(time.Hour), "2026-01-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := Clock{Location: tc.loc, NowFunc: func() time.Time { return tc.now }}
			for range 100 {
				if !c.Now().Equal(tc.now) || c.Today().Format(time.DateOnly) != tc.want || !c.IsToday(New(instant)) {
					t.Fatalf("unexpected reading: %v", c.Now())
				}
			}
		})
	}
}

func TestClockAcrossSkippedDate(t *testing.T) {
	loc, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	// The date line change skipped 2011-12-30.
	c := Clock{Location: loc, NowFunc: func() time.Time {
		return time.Date(2011, 12, 31, 12, 0, 0, 0, loc)
	}}
	if got := c.Yesterday().ToDateString(); got != "2011-12-29" {
		t.Fatalf("previous observed date: %s", got)
	}
}
