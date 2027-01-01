package carbon

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestCalendarMonthsAndYears(t *testing.T) {
	loc := time.FixedZone("NPT", 5*3600+45*60)
	at := func(y int, m time.Month, d int) Time {
		return New(time.Date(y, m, d, 12, 34, 56, 123456789, loc))
	}
	jan := at(2025, 1, 31)
	leap := at(2024, 2, 29)
	for _, tc := range []struct {
		name      string
		got, want Time
	}{
		{"overflow", jan.AddMonths(1), at(2025, 3, 3)},
		{"clamp", jan.AddMonthsNoOverflow(1), at(2025, 2, 28)},
		{"anchored", jan.AddMonthsNoOverflow(2), at(2025, 3, 31)},
		{"chained", jan.AddMonthsNoOverflow(1).AddMonthsNoOverflow(1), at(2025, 3, 28)},
		{"previous month", at(2024, 3, 31).AddMonthsNoOverflow(-1), leap},
		{"previous year", jan.AddMonths(-1), at(2024, 12, 31)},
		{"multiple years", jan.AddMonthsNoOverflow(-14), at(2023, 11, 30)},
		{"leap overflow", leap.AddYears(1), at(2025, 3, 1)},
		{"leap clamp", leap.AddYearsNoOverflow(-1), at(2023, 2, 28)},
		{"next leap", leap.AddYearsNoOverflow(4), at(2028, 2, 29)},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	if jan != at(2025, 1, 31) || leap != at(2024, 2, 29) {
		t.Fatal("arithmetic changed the receiver")
	}
}

func TestCalendarWeeks(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		month time.Month
		day   int
		hours int
	}{
		{time.March, 7, 167},
		{time.November, 1, 169},
	} {
		start := New(time.Date(2025, tc.month, tc.day, 12, 0, 0, 654321000, loc))
		end := start.AddWeeks(1)
		if end != start.AddDays(7) || end.Sub(start.Time) != time.Duration(tc.hours)*time.Hour || end.AddWeeks(-1) != start {
			t.Errorf("calendar week: %v -> %v", start, end)
		}
	}
}

func TestZeroCalendarSteps(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The second 01:30 could move back an hour if reconstructed from its local fields.
	repeated := New(time.Date(2025, 11, 2, 6, 30, 0, 123456000, time.UTC).In(loc))
	for _, start := range []Time{{}, repeated} {
		for _, got := range []Time{
			start.AddWeeks(0), start.AddMonths(0), start.AddYears(0),
			start.AddMonthsNoOverflow(0), start.AddYearsNoOverflow(0),
		} {
			if got != start {
				t.Errorf("zero step: %v -> %v", start, got)
			}
		}
	}
}
