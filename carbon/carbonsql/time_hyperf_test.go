package carbonsql_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/carbonsql"
)

// Compare UTC instants and precision only. CarbonImmutable does not exercise a driver.
func TestHyperfCarbonSQLTime(t *testing.T) {
	home := os.Getenv("HYPERF_PHP_HOME")
	if home == "" {
		t.Skip("set HYPERF_PHP_HOME to run the CarbonImmutable reference")
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/time.php")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP reference: %v %s", err, out)
	}
	var php []struct{ Input, Seconds, Micros string }
	if err := json.Unmarshal(out, &php); err != nil || len(php) != 2 {
		t.Fatalf("unexpected PHP times: %v %s", err, out)
	}
	for _, ref := range php {
		input, err := time.Parse(time.RFC3339Nano, ref.Input)
		if err != nil {
			t.Fatal(err)
		}
		want, err := time.Parse(time.DateTime+".000000", ref.Micros)
		if err != nil {
			t.Fatal(err)
		}
		value, err := (carbonsql.NullTime{Time: carbon.New(input), Valid: true}).Value()
		if err != nil || value != want {
			t.Errorf("Value(%s): %v, %v, PHP UTC %v", ref.Input, value, err, want)
		}
		// The default PHP string discards the fractional part.
		for _, tc := range []struct {
			src  any
			want time.Time
		}{
			{ref.Input, want},
			{[]byte(ref.Micros), want},
			{ref.Seconds, want.Truncate(time.Second)},
		} {
			var got carbonsql.NullTime
			if err := got.Scan(tc.src); err != nil || !got.Valid || got.Time.Time != tc.want {
				t.Errorf("Scan(%q): %+v, %v, want %v", tc.src, got, err, tc.want)
			}
		}
	}
	t.Logf("CarbonImmutable %s", out)
}
