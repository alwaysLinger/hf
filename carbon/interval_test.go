package carbon

import (
	"math"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestIntervalOrderAndAnchoring(t *testing.T) {
	loc := time.FixedZone("NPT", 5*3600+45*60)
	date := func(y int, m time.Month, d int) Time { return New(time.Date(y, m, d, 12, 34, 56, 123456000, loc)) }
	jan := date(2025, 1, 31)
	for _, tc := range []struct {
		start Time
		step  Interval
		want  Time
	}{
		{jan, Interval{Months: 1}, date(2025, 2, 28)},
		{jan, Interval{Months: 1, Days: 1}, date(2025, 3, 1)},
		{date(2024, 2, 29), Interval{Years: 1, Months: 1}, date(2025, 3, 29)},
		{date(2025, 3, 31), Interval{Years: -1, Months: -1, Days: -1}, date(2024, 2, 28)},
		{date(1, 1, 1), Interval{Days: 3652058}, date(9999, 12, 31)},
		{date(9999, 12, 31), Interval{Months: -119987}, date(1, 1, 31)},
	} {
		if got, err := tc.step.AddTo(tc.start); err != nil || got != tc.want {
			t.Errorf("%v + %+v = %v, %v; want %v", tc.start, tc.step, got, err, tc.want)
		}
	}
	step := Interval{Months: 1, Days: 1}
	if got, err := step.at(jan, 2); err != nil || got != date(2025, 4, 2) {
		t.Fatalf("anchored: %v, %v", got, err)
	}
}

func TestIntervalUsesLocalDays(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		month      time.Month
		day, hours int
	}{
		{3, 8, 23}, {11, 1, 25},
	} {
		start := New(time.Date(2025, tc.month, tc.day, 12, 0, 0, 0, loc))
		got, err := (Interval{Days: 1}).AddTo(start)
		if err != nil || got.Hour() != 12 || got.Sub(start.Time) != time.Duration(tc.hours)*time.Hour {
			t.Errorf("%v -> %v, %v", start, got, err)
		}
	}
}

func TestIntervalRejectsInvalidStepsAndOverflow(t *testing.T) {
	start := New(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, step := range []Interval{{}, {Years: 1, Months: -1}, {Months: -1, Days: 1}, {Years: -1, Days: 1}, {Years: 9998, Months: 12}, {Years: -9998, Months: -12}, {Years: math.MinInt}, {Months: math.MaxInt}, {Days: math.MinInt}} {
		if _, err := step.direction(); err == nil {
			t.Errorf("accepted direction for %+v", step)
		}
		if got, err := step.AddTo(start); err == nil || !got.IsZero() {
			t.Errorf("accepted %+v: %v, %v", step, got, err)
		}
	}
	for _, step := range []Interval{{Years: 2}, {Months: -2}, {Days: 2}} {
		for _, n := range []int{0, -1, math.MinInt, math.MaxInt} {
			if got, err := step.at(start, n); err == nil || !got.IsZero() {
				t.Errorf("accepted %+v times %d: %v, %v", step, n, got, err)
			}
		}
	}
	for _, tc := range []struct {
		start Time
		days  int
	}{
		{Time{}, 1},
		{New(time.Date(0, 12, 31, 12, 0, 0, 0, time.UTC)), 1},
		{New(time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)), -1},
		{New(time.Date(9999, 12, 31, 12, 0, 0, 0, time.UTC)), 1},
	} {
		if got, err := (Interval{Days: tc.days}).AddTo(tc.start); err == nil || !got.IsZero() {
			t.Errorf("accepted %v + %d days: %v, %v", tc.start, tc.days, got, err)
		}
	}
}

func TestIntervalRejectsSkippedDayStall(t *testing.T) {
	loc, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ day, hour, step int }{{29, 0, 1}, {31, 12, -1}} {
		start := New(time.Date(2011, 12, tc.day, tc.hour, 0, 0, 0, loc))
		got, err := (Interval{Days: tc.step}).AddTo(start)
		if err == nil || !got.IsZero() {
			t.Errorf("stalled step from %v: %v %v", start, got, err)
		}
	}
}
