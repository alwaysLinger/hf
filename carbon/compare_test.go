package carbon

import (
	"testing"
	"time"
)

func TestSameDayUsesReceiverLocation(t *testing.T) {
	east := time.FixedZone("NPT", 5*3600+45*60)
	local := New(time.Date(2025, 2, 1, 0, 15, 0, 0, east))
	utc := New(local.UTC())
	if !local.IsSameDay(utc) || !utc.IsSameDay(local) {
		t.Fatal("the same instant must compare equal in either location")
	}
	// Both instants fall on Saturday in Nepal, but only the latter does in UTC.
	later := New(time.Date(2025, 2, 1, 1, 0, 0, 0, time.UTC))
	if !local.IsSameDay(later) || later.IsSameDay(local) {
		t.Fatal("expected a single local date but two UTC dates")
	}
	if local.IsSameDay(local.AddDays(1)) || local.IsSameDay(New(local.AddDate(1, 0, 0))) {
		t.Fatal("different dates compared equal")
	}
}

func TestCalendarPredicatesAndFormats(t *testing.T) {
	east := time.FixedZone("NPT", 5*3600+45*60)
	saturday := New(time.Date(2025, 2, 1, 0, 15, 3, 123456789, east))
	if !saturday.IsWeekend() || !saturday.AddDays(1).IsWeekend() || New(saturday.UTC()).IsWeekend() {
		t.Fatal("weekend must use the local weekday")
	}
	if saturday.ToDateString() != "2025-02-01" || saturday.ToDateTimeString() != "2025-02-01 00:15:03" {
		t.Fatalf("unexpected local formats: %q %q", saturday.ToDateString(), saturday.ToDateTimeString())
	}
	for year, want := range map[int]bool{1900: false, 2000: true, 2024: true, 2025: false, 2100: false} {
		date := New(time.Date(year, 1, 1, 0, 0, 0, 0, east))
		if date.IsLeapYear() != want {
			t.Errorf("year %d: want leap=%t", year, want)
		}
	}
}

func TestHalfOpenRange(t *testing.T) {
	start := New(time.Date(2025, 2, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600)))
	end := start.AddDays(1)
	last := New(end.Add(-time.Microsecond))
	if !New(start.UTC()).InRange(start, end) || !last.InRange(start, end) {
		t.Fatal("missing lower bound or final microsecond")
	}
	if New(start.Add(-time.Microsecond)).InRange(start, end) || end.InRange(start, end) {
		t.Fatal("included a point outside [start, end)")
	}
	if start.InRange(start, start) || last.InRange(end, start) {
		t.Fatal("empty or reversed range accepted")
	}
}

func TestAbsentTimeComparisons(t *testing.T) {
	var zero Time
	day := New(zero.Add(time.Hour))
	if zero.IsSameDay(zero) || zero.IsSameDay(day) || day.IsSameDay(zero) || zero.IsLeapYear() || zero.IsWeekend() {
		t.Fatal("an absent time matched a calendar predicate")
	}
	before := New(zero.Add(-time.Hour))
	if zero.InRange(before, day) || day.InRange(zero, day.AddDays(1)) || before.InRange(before, zero) {
		t.Fatal("range accepted an absent value")
	}
	if zero.ToDateString() != "" || zero.ToDateTimeString() != "" {
		t.Fatal("an absent time produced a date string")
	}
}
