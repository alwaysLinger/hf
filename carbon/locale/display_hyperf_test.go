package locale_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/locale"
)

func TestHyperfCarbonDisplay(t *testing.T) {
	home := os.Getenv("HYPERF_PHP_HOME")
	if home == "" {
		t.Skip("set HYPERF_PHP_HOME to run the CarbonImmutable reference")
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/display.php")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PHP reference: %v %s", err, out)
	}
	type display struct {
		ISO  map[string]string
		Diff map[int]string
	}
	var php struct {
		Now    string
		Zh, En display
	}
	if err := json.Unmarshal(out, &php); err != nil {
		t.Fatalf("decode PHP: %v %s", err, out)
	}
	now, err := time.Parse(time.RFC3339, php.Now)
	if err != nil {
		t.Fatal(err)
	}
	clock := carbon.Clock{Location: now.Location(), NowFunc: func() time.Time { return now }}
	for _, tc := range []struct {
		lang            string
		ref             display
		phpZero, hfZero string
	}{
		{"zh", php.Zh, "0秒前", "刚刚"},
		{"en", php.En, "0 seconds ago", "just now"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			f := locale.Formatter{Locale: tc.lang, Clock: clock}
			for _, pattern := range []string{"YYYY年M月D日 dddd", "dddd, MMMM D, YYYY", "HH:mm:ss", "L", "LL"} {
				want := tc.ref.ISO[pattern]
				if got, err := f.ISOFormat(carbon.New(now), pattern); err != nil || want == "" || got != want {
					t.Errorf("ISOFormat(%q): %q, %v, PHP %q", pattern, got, err, want)
				}
			}
			for _, unit := range []time.Duration{time.Second, time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
				for _, n := range []int{-2, -1, 1, 2} {
					d := time.Duration(n) * unit
					want := tc.ref.Diff[int(d/time.Second)]
					if got, err := f.DiffForHumans(carbon.New(now.Add(d))); err != nil || want == "" || got != want {
						t.Errorf("DiffForHumans(%s): %q, %v, PHP %q", d, got, err, want)
					}
				}
			}
			// HF labels equality as the present. Carbon reports zero seconds in the past.
			got, err := f.DiffForHumans(carbon.New(now))
			if err != nil || got != tc.hfZero || tc.ref.Diff[0] != tc.phpZero {
				t.Errorf("equal instants: HF %q, %v, PHP %q, want %q and %q", got, err, tc.ref.Diff[0], tc.hfZero, tc.phpZero)
			}
		})
	}
	t.Logf("CarbonImmutable %s", out)
}
