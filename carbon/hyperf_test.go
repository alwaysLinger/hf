package carbon_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
)

func TestHyperfCarbonCalendar(t *testing.T) {
	home := os.Getenv("HYPERF_PHP_HOME")
	if home == "" {
		t.Skip("set HYPERF_PHP_HOME to run the CarbonImmutable reference")
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/reference.php")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP reference: %v %s", err, out)
	}
	var want map[string]string
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("decode PHP: %v %s", err, out)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(year int, month time.Month, day int) carbon.Time {
		return carbon.New(time.Date(year, month, day, 12, 34, 56, 123456000, loc))
	}
	jan, leap := at(2025, 1, 31), at(2024, 2, 29)
	dates := map[string]carbon.Time{
		"overflow":     jan.AddMonths(1),
		"clamp":        jan.AddMonthsNoOverflow(1),
		"anchored":     jan.AddMonthsNoOverflow(2),
		"chained":      jan.AddMonthsNoOverflow(1).AddMonthsNoOverflow(1),
		"previous":     at(2024, 3, 31).AddMonthsNoOverflow(-1),
		"leapOverflow": leap.AddYears(1),
		"leapClamp":    leap.AddYearsNoOverflow(-1),
		"spring":       at(2025, 3, 8).AddWeeks(1),
		"fall":         at(2025, 11, 8).AddWeeks(-1),
	}
	dates["springStart"], dates["springEnd"] = at(2025, 3, 9).DayBounds()
	dates["fallStart"], dates["fallEnd"] = at(2025, 11, 2).DayBounds()
	dates["weekStart"], dates["weekEnd"], err = at(2025, 1, 1).WeekBounds(time.Monday)
	if err != nil {
		t.Fatal(err)
	}
	dates["monthStart"], dates["monthEnd"] = leap.MonthBounds()
	dates["quarterStart"], dates["quarterEnd"] = at(2024, 12, 31).QuarterBounds()
	dates["yearStart"], dates["yearEnd"] = leap.YearBounds()
	if len(want) != len(dates) {
		t.Fatalf("PHP returned %d dates, want %d", len(want), len(dates))
	}
	for name, date := range dates {
		if got := date.Format("2006-01-02 15:04:05.000000-07:00"); got != want[name] {
			t.Errorf("%s: Go %q, PHP %q", name, got, want[name])
		}
	}
	t.Logf("CarbonImmutable %s", out)
}
