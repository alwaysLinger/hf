package carbon

import (
	"slices"
	"testing"
	"time"
)

func collectDates(p Period) ([]string, error) {
	var dates []string
	for d, err := range p.Dates() {
		if err != nil {
			return dates, err
		}
		dates = append(dates, d.ToDateString())
	}
	return dates, nil
}

func TestPeriodMonths(t *testing.T) {
	first := New(time.Date(2025, 1, 31, 12, 0, 0, 0, time.UTC))
	last := first.AddMonths(2)
	p := Period{Start: first, End: last, Step: Interval{Months: 1}}
	check := func(want ...string) {
		t.Helper()
		got, err := collectDates(p)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	}
	check("2025-01-31", "2025-02-28", "2025-03-31")
	p.Cumulative = true
	check("2025-01-31", "2025-02-28", "2025-03-28")
	p = Period{Start: last, End: first, Step: Interval{Months: -1}}
	check("2025-03-31", "2025-02-28", "2025-01-31")
	p.ExcludeEnd = true
	check("2025-03-31", "2025-02-28")
	p.ExcludeStart = true
	check("2025-02-28")
	p.End = last
	check()
	p.ExcludeStart, p.ExcludeEnd = false, false
	check("2025-03-31")
	p.ExcludeStart = true
	check()
}

func TestPeriodFilteringAndLimit(t *testing.T) {
	fri := New(time.Date(2025, 5, 2, 18, 0, 0, 0, time.UTC))
	cal := WorkCalendar{IsWorkday: func(day Time) bool { return day.Day() == 3 || (!day.IsWeekend() && day.Day() != 5) }}
	p := Period{Start: fri, End: fri.AddDays(12), Step: Interval{Days: 1}, ExcludeStart: true, Filter: cal.IsWorkday, Limit: 2}
	for range 2 {
		got, err := collectDates(p)
		if err != nil || !slices.Equal(got, []string{"2025-05-03", "2025-05-06"}) {
			t.Fatal(got, err)
		}
	}
	calls := 0
	p.Filter = func(Time) bool { calls++; return false }
	if got, err := collectDates(p); err != nil || len(got) != 0 || calls != 12 {
		t.Fatal(got, err, calls)
	}
}

func TestPeriodEarlyStop(t *testing.T) {
	calls := 0
	first := New(time.Date(1, 1, 1, 12, 0, 0, 0, time.UTC))
	p := Period{Start: first, End: New(time.Date(9999, 12, 31, 12, 0, 0, 0, time.UTC)), Step: Interval{Days: 1}, Filter: func(Time) bool { calls++; return true }}
	seq := p.Dates()
	if calls != 0 {
		t.Fatal("eager filter")
	}
	for d, err := range seq {
		if err != nil || d != first {
			t.Fatal(d, err)
		}
		break
	}
	if calls != 1 {
		t.Fatal("unexpected filter calls", calls)
	}
	p.Limit = 1
	calls = 0
	if got, err := collectDates(p); err != nil || len(got) != 1 || calls != 1 {
		t.Fatal(got, err, calls)
	}
}

func TestPeriodInvalid(t *testing.T) {
	a := New(time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC))
	b := a.AddDays(1)
	step := Interval{Days: 1}
	for _, p := range []Period{
		{Start: a, End: b}, {Start: a, End: a}, {End: b, Step: step}, {Start: a, Step: step},
		{Start: b, End: a, Step: step}, {Start: a, End: b, Step: Interval{Days: -1}},
		{Start: a, End: b, Step: Interval{Months: 1, Days: -1}},
		{Start: a, End: b, Step: step, Limit: -1},
	} {
		calls := 0
		for d, err := range p.Dates() {
			calls++
			if !d.IsZero() || err == nil || calls > 1 {
				t.Fatalf("bad failure: %v %v", d, err)
			}
		}
		if calls != 1 {
			t.Fatalf("no failure for %+v", p)
		}
	}
}

func TestPeriodRejectsStalledDates(t *testing.T) {
	loc, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	a := New(time.Date(2011, 12, 29, 12, 0, 0, 0, loc))
	p := Period{Start: a, End: a.AddDays(5), Step: Interval{Days: 1}}
	got, err := collectDates(p)
	if err == nil || !slices.Equal(got, []string{"2011-12-29", "2011-12-31"}) {
		t.Fatalf("unexpected stalled dates %v, %v", got, err)
	}
}

func TestPeriodDSTAndEndpoint(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	a := New(time.Date(2025, 3, 8, 12, 0, 0, 0, loc))
	b := New(a.AddDays(1).UTC())
	p := Period{Start: a, End: b, Step: Interval{Days: 1}}
	if got, err := collectDates(p); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	p.End = New(b.Add(-time.Microsecond))
	if got, err := collectDates(p); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
}

func TestPeriodStopsBeforeUnneededOverflow(t *testing.T) {
	start := New(time.Date(9999, 12, 30, 0, 0, 0, 0, time.UTC))
	p := Period{Start: start, End: start.AddDays(1), Step: Interval{Months: 1}, Limit: 1}
	if got, err := collectDates(p); err != nil || !slices.Equal(got, []string{"9999-12-30"}) {
		t.Fatal(got, err)
	}
	p.Limit = 0
	if got, err := collectDates(p); err == nil || !slices.Equal(got, []string{"9999-12-30"}) {
		t.Fatal(got, err)
	}
}
