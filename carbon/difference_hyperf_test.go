package carbon_test

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
)

func TestHyperfCarbonDifferences(t *testing.T) {
	home := os.Getenv("HYPERF_PHP_HOME")
	if home == "" {
		t.Skip("set HYPERF_PHP_HOME to run the CarbonImmutable reference")
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/difference.php")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP reference: %v %s", err, out)
	}
	var php map[string]struct {
		Start, End          string
		Hours, Days, Months float64
		Weekdays            int
	}
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("decode PHP: %v %s", err, out)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	cal := carbon.WorkCalendar{}
	// PHP fractions and HF calendar counts intentionally differ at partial days and month ends.
	cases := []struct {
		name                         string
		hours, phpDays, phpMonths    float64
		days, months, weekdays, step int
	}{
		{"midnight", 1.0 / 30, 1.0 / 720, 1.0 / (720 * 31), 1, 0, 1, 0},
		{"sameDay", 23, 23.0 / 24, 23.0 / (24 * 31), 0, 0, 0, 0},
		{"spring", 23, 1, 1.0 / 31, 1, 0, 0, 0},
		{"fall", 25, 1, 1.0 / 30, 1, 0, 0, 0},
		{"monthEnd", 672, 28, 28.0 / 31, 28, 1, 20, 0},
		{"reverse", -672, -28, -28.0 / 31, -28, -1, -20, 0},
		{"nextWeekday", 47, 2, 2.0 / 31, 2, 0, 0, 1},
		{"lastWeekday", -24, -1, -1.0 / 31, -1, 0, -1, -1},
	}
	if len(php) != len(cases) {
		t.Fatalf("PHP returned %d differences, want %d", len(php), len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := php[tc.name]
			start, err := carbon.ParseInLocation(time.RFC3339, ref.Start, loc)
			if err != nil {
				t.Fatal(err)
			}
			end, err := carbon.ParseInLocation(time.RFC3339, ref.End, loc)
			if err != nil {
				t.Fatal(err)
			}
			hours := end.Sub(start.Time).Hours()
			if math.Abs(ref.Hours-tc.hours) > 1e-12 || math.Abs(hours-ref.Hours) > 1e-12 ||
				math.Abs(ref.Days-tc.phpDays) > 1e-12 || math.Abs(ref.Months-tc.phpMonths) > 1e-12 {
				t.Errorf("PHP %+v, HF hours %v, want %+v", ref, hours, tc)
			}
			if days, err := start.CalendarDaysUntil(end); err != nil || days != tc.days {
				t.Errorf("calendar days: %d, %v, want %d", days, err, tc.days)
			}
			if months, err := start.FullMonthsUntil(end); err != nil || months != tc.months {
				t.Errorf("full months: %d, %v, want %d", months, err, tc.months)
			}
			if n, err := cal.Count(start, end); err != nil || n != ref.Weekdays || n != tc.weekdays {
				t.Errorf("weekdays: HF %d, %v, PHP %d, want %d", n, err, ref.Weekdays, tc.weekdays)
			}
			if tc.step != 0 {
				if got, err := cal.Add(start, tc.step); err != nil || got != end {
					t.Errorf("workday shift: HF %v, %v, PHP %v", got, err, end)
				}
			}
		})
	}
	t.Logf("CarbonImmutable %s", out)
}
