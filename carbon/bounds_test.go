package carbon

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestDayBounds(t *testing.T) {
	for _, tc := range []struct {
		zone, start, end string
		hours            int
	}{
		{"America/New_York", "2025-03-09T00:00:00-05:00", "2025-03-10T00:00:00-04:00", 23},
		{"America/New_York", "2025-11-02T00:00:00-04:00", "2025-11-03T00:00:00-05:00", 25},
		{"America/Sao_Paulo", "2018-11-04T01:00:00-02:00", "2018-11-05T00:00:00-02:00", 23},
		{"Asia/Amman", "2021-10-29T00:00:00+03:00", "2021-10-30T00:00:00+02:00", 25},
		{"Pacific/Apia", "2011-12-29T00:00:00-10:00", "2011-12-31T00:00:00+14:00", 24},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		first, err := time.ParseInLocation(time.RFC3339, tc.start, loc)
		if err != nil {
			t.Fatal(err)
		}
		start, end := New(first.Add(12 * time.Hour)).DayBounds()
		if start.Location() != loc || end.Location() != loc || start.Format(time.RFC3339) != tc.start ||
			end.Format(time.RFC3339) != tc.end || end.Sub(start.Time) != time.Duration(tc.hours)*time.Hour {
			t.Errorf("%s: [%v, %v)", tc.zone, start, end)
		}
		_, prevEnd := New(start.Add(-time.Microsecond)).DayBounds()
		nextStart, _ := end.DayBounds()
		if prevEnd != start || nextStart != end {
			t.Errorf("%s: nonadjacent bounds %v [%v, %v) %v", tc.zone, prevEnd, start, end, nextStart)
		}
	}
}

func TestCalendarBounds(t *testing.T) {
	loc := time.FixedZone("NPT", 5*3600+45*60)
	at := func(year int, month time.Month, day int) Time {
		return New(time.Date(year, month, day, 0, 0, 0, 0, loc))
	}
	leap := New(time.Date(2024, 2, 29, 23, 59, 59, 999999000, loc))
	dec := at(2024, 12, 31)
	for _, tc := range []struct {
		name       string
		bounds     func() (Time, Time)
		start, end Time
	}{
		{"day", leap.DayBounds, at(2024, 2, 29), at(2024, 3, 1)},
		{"month", leap.MonthBounds, at(2024, 2, 1), at(2024, 3, 1)},
		{"year end", dec.MonthBounds, at(2024, 12, 1), at(2025, 1, 1)},
		{"quarter end", at(2024, 6, 30).QuarterBounds, at(2024, 4, 1), at(2024, 7, 1)},
		{"last quarter", dec.QuarterBounds, at(2024, 10, 1), at(2025, 1, 1)},
		{"year", leap.YearBounds, at(2024, 1, 1), at(2025, 1, 1)},
	} {
		if start, end := tc.bounds(); start != tc.start || end != tc.end {
			t.Errorf("%s: [%v, %v), want [%v, %v)", tc.name, start, end, tc.start, tc.end)
		}
	}
	for i, first := range []time.Weekday{time.Saturday, time.Sunday, time.Monday, time.Tuesday} {
		start, end, err := dec.WeekBounds(first)
		if err != nil || start != at(2024, 12, 28+i) || end != at(2025, 1, 4+i) {
			t.Errorf("week from %v: [%v, %v), %v", first, start, end, err)
		}
	}
}

func TestAbsentAndInvalidBounds(t *testing.T) {
	var absent Time
	for _, bounds := range []func() (Time, Time){absent.DayBounds, absent.MonthBounds, absent.QuarterBounds, absent.YearBounds} {
		if start, end := bounds(); start != absent || end != absent {
			t.Errorf("absent: [%v, %v)", start, end)
		}
	}
	if start, end, err := absent.WeekBounds(time.Monday); start != absent || end != absent || err != nil {
		t.Errorf("absent week: [%v, %v), %v", start, end, err)
	}
	value := New(time.Unix(0, 0))
	for _, first := range []time.Weekday{-1, 7} {
		if start, end, err := value.WeekBounds(first); err == nil || start != absent || end != absent {
			t.Errorf("invalid first weekday %d: [%v, %v), %v", first, start, end, err)
		}
	}
}

func TestDiscontinuousCalendarBounds(t *testing.T) {
	loc, err := time.LoadLocation("America/St_Johns")
	if err != nil {
		t.Fatal(err)
	}
	// On November 1, 2009 the clock moved from 00:01 to October 31 at 23:01.
	// Both dates, and the weeks and months on either side, are disconnected.
	for _, minute := range []int{29, 30, 31, 90} {
		instant := time.Date(2009, 11, 1, 2, minute, 0, 0, time.UTC)
		c := Clock{Location: loc, NowFunc: func() time.Time { return instant }}
		value := c.Now()
		start, end := value.DayBounds()
		ms, me := value.MonthBounds()
		ws, we, err := value.WeekBounds(time.Sunday)
		if err != nil || !start.IsZero() || !end.IsZero() || !ms.IsZero() || !me.IsZero() || !ws.IsZero() || !we.IsZero() {
			t.Errorf("%v: day [%v, %v), month [%v, %v), week [%v, %v), %v", value, start, end, ms, me, ws, we, err)
		}
		if !c.Today().IsZero() || !c.Tomorrow().IsZero() || !c.Yesterday().IsZero() {
			t.Errorf("ambiguous clock bounds for %v", value)
		}
		// The rollback stays inside one quarter, so the quarter remains contiguous.
		if !value.InRange(value.QuarterBounds()) {
			t.Errorf("missing quarter for %v", value)
		}
	}
	if start, end := New(time.Date(1, 1, 1, 12, 0, 0, 0, time.UTC)).DayBounds(); !start.IsZero() || !end.IsZero() {
		t.Fatalf("reserved zero boundary: [%v, %v)", start, end)
	}
}
