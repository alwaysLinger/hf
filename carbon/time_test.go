package carbon

import (
	"encoding/json"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestWireTime(t *testing.T) {
	var value Time
	if err := json.Unmarshal([]byte(`"2025-02-01T01:02:03.123456789+08:00"`), &value); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(value)
	if err != nil || string(got) != `"2025-01-31T17:02:03.123456Z"` {
		t.Fatalf("%s %v", got, err)
	}
	if err = json.Unmarshal([]byte(`"bad date"`), &value); err == nil || value.IsZero() {
		t.Fatal("invalid date accepted or original changed")
	}
	if err = json.Unmarshal([]byte("null"), &value); err != nil || !value.IsZero() {
		t.Fatalf("clear: %v %v", value, err)
	}
	if b, err := json.Marshal(value); err != nil || string(b) != "null" {
		t.Fatalf("%s %v", b, err)
	}
}

func TestCalendarDays(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := New(time.Date(2025, 3, 8, 12, 0, 0, 0, loc))
	end := start.AddDays(1)
	if start.Day() != 8 || end.Hour() != 12 || end.Sub(start.Time) != 23*time.Hour {
		t.Fatalf("%v -> %v", start, end)
	}
}
