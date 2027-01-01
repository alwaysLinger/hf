package carbon

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestCalendarDaysUntil(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(month time.Month, day, hour, minute int) Time {
		return New(time.Date(2025, month, day, hour, minute, 0, 0, loc))
	}
	for _, tc := range []struct {
		start, end Time
		days       int
		elapsed    time.Duration
	}{
		{at(1, 31, 23, 59), at(2, 1, 0, 1), 1, 2 * time.Minute},
		{at(2, 1, 0, 0), at(2, 1, 23, 0), 0, 23 * time.Hour},
		{at(3, 9, 0, 0), at(3, 10, 0, 0), 1, 23 * time.Hour},
		{at(11, 2, 0, 0), at(11, 3, 0, 0), 1, 25 * time.Hour},
	} {
		if elapsed := tc.end.Sub(tc.start.Time); elapsed != tc.elapsed {
			t.Errorf("elapsed %v, want %v", elapsed, tc.elapsed)
		}
		checkDifference(t, tc.start, tc.end, tc.days, 0)
		checkDifference(t, tc.end, tc.start, -tc.days, 0)
	}
}

func TestFullMonthsUntil(t *testing.T) {
	at := func(y int, m time.Month, d int) Time {
		return New(time.Date(y, m, d, 12, 0, 0, 1000, time.UTC))
	}
	jan, feb, leap := at(2025, 1, 31), at(2025, 2, 28), at(2024, 2, 29)
	for _, tc := range []struct {
		start, end   Time
		days, months int
	}{
		{jan, jan, 0, 0},
		{jan, feb, 28, 1},
		{jan, New(feb.Add(-time.Microsecond)), 28, 0},
		{jan, at(2025, 3, 30), 58, 1},
		{jan, at(2025, 3, 31), 59, 2},
		{leap, feb, 365, 12},
		{leap, New(feb.Add(-time.Microsecond)), 365, 11},
		{at(1, 1, 1), at(9999, 12, 31), 3652058, 119987},
	} {
		checkDifference(t, tc.start, tc.end, tc.days, tc.months)
		checkDifference(t, tc.end, tc.start, -tc.days, -tc.months)
	}
}

func TestDifferenceUsesStartLocation(t *testing.T) {
	east := time.FixedZone("NPT", 5*3600+45*60)
	jan := New(time.Date(2025, 1, 31, 23, 0, 0, 0, east))
	checkDifference(t, jan, New(jan.UTC()), 0, 0)
	end := New(time.Date(2025, 2, 28, 19, 0, 0, 0, time.UTC))
	checkDifference(t, jan, end, 29, 1) // March 1 in Nepal
	checkDifference(t, end, jan, -28, -1)

	apia, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	before := New(time.Date(2011, 12, 29, 12, 0, 0, 0, apia))
	checkDifference(t, before, New(before.Add(24*time.Hour)), 2, 0) // skipped December 30
}

func TestFullMonthsAcrossClockChanges(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The anchor is a skipped wall time. Use Go's AddDate resolution.
	start := New(time.Date(2025, 2, 9, 2, 30, 0, 0, ny))
	anchor := New(start.AddDate(0, 1, 0))
	checkDifference(t, start, anchor, 28, 1)
	checkDifference(t, start, New(anchor.Add(-time.Microsecond)), 28, 0)

	loc, err := time.LoadLocation("America/St_Johns")
	if err != nil {
		t.Fatal(err)
	}
	// At 00:01 the clock went back to 23:01 on the previous date.
	before := New(time.Date(2009, 11, 1, 2, 30, 0, 0, time.UTC).In(loc))
	checkDifference(t, before, New(before.Add(time.Minute)), -1, 0)
}

func TestDifferenceRejectsMissingOrOutOfRangeDates(t *testing.T) {
	east := time.FixedZone("east", 3600)
	v := New(time.Date(2025, 1, 1, 12, 0, 0, 0, east))
	for _, invalid := range []Time{{}, New(time.Date(0, 12, 31, 12, 0, 0, 0, east)), New(time.Date(10000, 1, 1, 0, 0, 0, 0, east))} {
		for _, pair := range [][2]Time{{v, New(invalid.UTC())}, {invalid, v}} {
			if n, err := pair[0].CalendarDaysUntil(pair[1]); err == nil || n != 0 {
				t.Errorf("invalid days %v: %d, %v", pair, n, err)
			}
			if n, err := pair[0].FullMonthsUntil(pair[1]); err == nil || n != 0 {
				t.Errorf("invalid months %v: %d, %v", pair, n, err)
			}
		}
	}
}

func checkDifference(t *testing.T, start, end Time, days, months int) {
	t.Helper()
	if got, err := start.CalendarDaysUntil(end); err != nil || got != days {
		t.Errorf("%v to %v: days %d, %v, want %d", start, end, got, err, days)
	}
	if got, err := start.FullMonthsUntil(end); err != nil || got != months {
		t.Errorf("%v to %v: months %d, %v, want %d", start, end, got, err, months)
	}
}

func TestFullMonthsKeepsReachedAnchorAfterRollback(t *testing.T) {
	loc, err := time.LoadLocation("America/St_Johns")
	if err != nil {
		t.Fatal(err)
	}
	oct := New(time.Date(2009, 10, 1, 0, 0, 0, 0, loc))
	// The first November midnight has already occurred when clocks turn back to October.
	end := New(time.Date(2009, 11, 1, 3, 0, 0, 0, time.UTC).In(loc))
	checkDifference(t, oct, end, 30, 1)
	checkDifference(t, end, oct, -30, -1)
}
