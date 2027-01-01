package carbon

import (
	"math"
	"testing"
	"time"
)

func TestWorkCalendarWeekends(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(day int) Time { return New(time.Date(2025, 3, day, 12, 30, 15, 123456789, loc)) }
	var c WorkCalendar
	fri, sat, mon := at(7), at(8), at(10)
	for _, tc := range []struct {
		start Time
		n     int
		want  Time
	}{
		{fri, 1, mon}, {sat, 1, mon}, {sat, -1, fri}, {sat, 0, sat}, {mon, -1, fri}, {fri, 6, at(17)},
	} {
		got, err := c.Add(tc.start, tc.n)
		if err != nil || got != tc.want {
			t.Errorf("Add(%v,%d) = %v, %v; want %v", tc.start, tc.n, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		a, b Time
		want int
	}{
		{fri, mon, 1}, {sat, mon, 0}, {mon, fri, -1}, {sat, sat, 0}, {fri, New(fri.Add(time.Hour)), 0},
		{fri, New(time.Date(2025, 3, 8, 2, 0, 0, 0, time.UTC)), 0},
	} {
		got, err := c.Count(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("Count(%v,%v) = %d, %v; want %d", tc.a, tc.b, got, err, tc.want)
		}
	}
}

func TestWorkCalendarOverrides(t *testing.T) {
	loc := time.FixedZone("NPT", 5*3600+45*60)
	fri := New(time.Date(2025, 5, 2, 16, 0, 0, 0, loc))
	c := WorkCalendar{IsWorkday: func(day Time) bool {
		if day.Location() != loc || day.Hour() != 0 {
			t.Fatalf("wrong calendar date: %v", day)
		}
		// Saturday is a make-up day. Monday is a holiday.
		return day.Day() == 3 || (!day.IsWeekend() && day.Day() != 5)
	}}
	if got, err := c.Add(fri, 1); err != nil || got != fri.AddDays(1) {
		t.Fatalf("make-up: %v %v", got, err)
	}
	if got, err := c.Add(fri, 2); err != nil || got != fri.AddDays(4) {
		t.Fatalf("holiday: %v %v", got, err)
	}
	if got, err := c.Count(fri.AddDays(4), fri.AddDays(1)); err != nil || got != -1 {
		t.Fatalf("reverse: %d %v", got, err)
	}
}

func TestWorkCalendarLimits(t *testing.T) {
	fri := New(time.Date(2025, 3, 7, 12, 0, 0, 0, time.UTC))
	calls := 0
	c := WorkCalendar{MaxDays: 3, IsWorkday: func(Time) bool { calls++; return false }}
	if got, err := c.Add(fri, 1); err == nil || !got.IsZero() || calls != 3 {
		t.Fatalf("no matches: %v %v, calls %d", got, err, calls)
	}
	if n, err := c.Count(fri, fri.AddDays(4)); err == nil || n != 0 || calls != 3 {
		t.Fatalf("count beyond limit: %v %v, calls %d", n, err, calls)
	}
	if n, err := c.Count(fri, fri.AddDays(3)); err != nil || n != 0 || calls != 6 {
		t.Fatalf("count at limit: %v %v, calls %d", n, err, calls)
	}
	for _, n := range []int{math.MinInt, math.MaxInt} {
		if got, err := c.Add(fri, n); err == nil || !got.IsZero() || calls != 6 {
			t.Fatalf("unreachable: %v %v, calls %d", got, err, calls)
		}
	}
	c.IsWorkday = nil
	if got, err := c.Add(fri, 1); err != nil || got != fri.AddDays(3) {
		t.Fatalf("exact limit: %v %v", got, err)
	}
	c.MaxDays = -1
	if _, err := c.Add(fri, 0); err == nil {
		t.Error("negative limit accepted")
	}
	if _, err := c.Count(fri, fri); err == nil {
		t.Error("negative limit accepted for Count")
	}
}

func TestWorkCalendarInvalidDates(t *testing.T) {
	c := WorkCalendar{IsWorkday: func(Time) bool { return true }}
	at := func(year int) Time { return New(time.Date(year, 1, 1, 12, 0, 0, 0, time.UTC)) }
	for _, start := range []Time{{}, at(0), at(1), at(10000)} {
		if got, err := c.Add(start, -1); err == nil || !got.IsZero() {
			t.Errorf("invalid start or result: %v, %v", got, err)
		}
	}
	if got, err := c.Add(at(10000).AddDays(-1), 1); err == nil || !got.IsZero() {
		t.Fatalf("overflow: %v %v", got, err)
	}
	if _, err := c.Count(at(2025), Time{}); err == nil {
		t.Fatal("empty end accepted")
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	gap := New(time.Date(2025, 3, 8, 2, 30, 0, 0, ny))
	if got, err := c.Add(gap, 1); err == nil || !got.IsZero() {
		t.Fatalf("skipped time: %v %v", got, err)
	}
	if got, err := c.Add(gap, 2); err != nil || got.Hour() != 2 || got.Day() != 10 {
		t.Fatalf("time drift: %v %v", got, err)
	}
}

func TestWorkCalendarSkippedDate(t *testing.T) {
	loc, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	start := New(time.Date(2011, 12, 29, 12, 0, 0, 0, loc))
	c := WorkCalendar{IsWorkday: func(Time) bool { return true }}
	end, err := c.Add(start, 1)
	if err != nil || end.ToDateString() != "2011-12-31" {
		t.Fatalf("skipped day: %v %v", end, err)
	}
	if n, err := c.Count(start, end); err != nil || n != 1 {
		t.Fatalf("double count: %d %v", n, err)
	}
	if back, err := c.Add(end, -1); err != nil || back != start {
		t.Fatalf("reverse: %v %v", back, err)
	}
}

func TestWorkCalendarDefaultBudget(t *testing.T) {
	start := New(time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC))
	calls := 0
	c := WorkCalendar{IsWorkday: func(Time) bool { calls++; return false }}
	if got, err := c.Add(start, -1); err == nil || !got.IsZero() || calls != 3660 {
		t.Fatalf("unbounded filter: %v %v, calls %d", got, err, calls)
	}
	c.MaxDays = 3661
	if got, err := c.Count(start, start.AddDays(3661)); err != nil || got != 0 || calls != 7321 {
		t.Fatalf("larger budget: %d %v, calls %d", got, err, calls)
	}
}

func TestWorkCalendarDiscontinuousDate(t *testing.T) {
	loc, err := time.LoadLocation("America/St_Johns")
	if err != nil {
		t.Fatal(err)
	}
	start := New(time.Date(2009, 10, 30, 12, 0, 0, 0, loc))
	var c WorkCalendar
	if got, err := c.Count(start, start.AddDays(4)); err == nil || got != 0 {
		t.Fatalf("partial count: %d %v", got, err)
	}
	if got, err := c.Add(start, 1); err == nil || !got.IsZero() {
		t.Fatalf("invalid date boundary: %v %v", got, err)
	}
}
