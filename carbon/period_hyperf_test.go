package carbon_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
)

func TestHyperfCarbonPeriod(t *testing.T) {
	home := os.Getenv("HYPERF_PHP_HOME")
	if home == "" {
		t.Skip("set HYPERF_PHP_HOME to run the CarbonPeriod reference")
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/period.php")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP reference: %v %s", err, out)
	}
	var php struct {
		Overflow, Clamped, Spring string
		Daily, Weekdays           []string
	}
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("decode PHP: %v %s", err, out)
	}
	if len(php.Daily) != 6 || len(php.Weekdays) != 2 {
		t.Fatalf("unexpected PHP periods: %s", out)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(m time.Month, day int) carbon.Time {
		return carbon.New(time.Date(2025, m, day, 12, 0, 0, 0, loc))
	}
	// An HF month clamps like addMonthNoOverflow. A PHP interval overflows by default.
	jan := at(1, 31)
	feb, err := (carbon.Interval{Months: 1}).AddTo(jan)
	if err != nil || feb.Format(time.RFC3339) != php.Clamped || php.Overflow != jan.AddMonths(1).Format(time.RFC3339) || php.Overflow == php.Clamped {
		t.Fatalf("month: HF %v, %v, PHP %s / %s", feb, err, php.Clamped, php.Overflow)
	}
	day := carbon.Interval{Days: 1}
	sat := at(3, 8)
	sun, err := day.AddTo(sat)
	if err != nil || sun.Format(time.RFC3339) != php.Spring || sun.Sub(sat.Time) != 23*time.Hour {
		t.Fatalf("day: HF %v, %v, PHP %s", sun, err, php.Spring)
	}
	check := func(p carbon.Period, want []string) {
		t.Helper()
		var got []string
		for d, err := range p.Dates() {
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == len(want) {
				t.Fatalf("unexpected extra date: %v", d)
			}
			got = append(got, d.Format(time.RFC3339))
		}
		if !slices.Equal(got, want) {
			t.Errorf("HF %v, PHP %v", got, want)
		}
	}
	p := carbon.Period{Start: at(3, 7), End: at(3, 12), Step: day}
	check(p, php.Daily)
	p.ExcludeStart, p.ExcludeEnd = true, true
	p.Filter = func(d carbon.Time) bool { return !d.IsWeekend() }
	check(p, php.Weekdays)
	t.Logf("CarbonPeriod %s", out)
}
