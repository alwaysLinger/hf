package locale_test

import (
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/locale"
)

func TestISOFormat(t *testing.T) {
	east := time.FixedZone("UTC+8", 8*3600)
	at := carbon.New(time.Date(2026, 3, 3, 4, 5, 6, 0, east))
	now := func() time.Time {
		t.Fatal("ISOFormat read the clock")
		return time.Time{}
	}
	for _, tc := range []struct {
		lang          string
		loc           *time.Location
		pattern, want string
	}{
		{"", nil, "dddd, MMMM D, YYYY [at] HH:mm:ss", "Monday, March 2, 2026 at 20:05:06"},
		{"en", east, "YYYYMMDD[T]HHmmss [YYYY Q]", "20260303T040506 YYYY Q"},
		{"zh", east, "YYYY年M月D日，dddd HH:mm:ss", "2026年3月3日，星期二 04:05:06"},
		{"ZH_cn", nil, "MM月DD日 dddd", "03月02日 星期一"},
		{"zH-CN", east, "dddd", "星期二"},
		{"fr", nil, "dddd, MMMM D", "Monday, March 2"},
		{"zhx", east, "dddd", "Tuesday"},
	} {
		f := locale.Formatter{Locale: tc.lang, Clock: carbon.Clock{Location: tc.loc, NowFunc: now}}
		if got, err := f.ISOFormat(at, tc.pattern); err != nil || got != tc.want {
			t.Errorf("ISOFormat(%q, %q) = %q, %v, want %q", tc.lang, tc.pattern, got, err, tc.want)
		}
	}
}

func TestISOFormatInvalidPattern(t *testing.T) {
	var f locale.Formatter
	at := carbon.New(time.Date(2026, 3, 3, 0, 0, 0, 0, time.UTC))
	for _, pattern := range []string{"", "YYYY\xff", "MMM", "LLL", "YYYY Q", "YYYY at HH", "YYYY[", "YYYY]", "YYYY[a[b]", "YYYY[a[b]c]"} {
		if got, err := f.ISOFormat(at, pattern); err == nil || got != "" {
			t.Errorf("ISOFormat(%q) = %q, %v, want empty string and error", pattern, got, err)
		}
	}
}

func TestISOFormatLocalYearLimits(t *testing.T) {
	west := time.FixedZone("UTC-1", -3600)
	east := time.FixedZone("UTC+1", 3600)
	first := carbon.New(time.Date(1, 1, 1, 0, 30, 0, 0, time.UTC))
	last := carbon.New(time.Date(9999, 12, 31, 23, 30, 0, 0, time.UTC))
	for _, tc := range []struct {
		at   carbon.Time
		loc  *time.Location
		want string
	}{
		{carbon.Time{}, east, ""},
		{first, west, ""},
		{last, east, ""},
		{carbon.New(first.Add(-time.Hour)), east, "0001"},
		{carbon.New(last.Add(time.Hour)), west, "9999"},
	} {
		f := locale.Formatter{Clock: carbon.Clock{Location: tc.loc}}
		if got, err := f.ISOFormat(tc.at, "YYYY"); got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("ISOFormat(%v in %v) = %q, %v, want %q", tc.at, tc.loc, got, err, tc.want)
		}
	}
}
