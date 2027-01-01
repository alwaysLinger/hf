package locale_test

import (
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/carbon/locale"
)

func TestDiffForHumans(t *testing.T) {
	now := time.Date(2025, 2, 1, 9, 30, 0, 999999000, time.UTC)
	reads := 0
	f := locale.Formatter{Clock: carbon.Clock{NowFunc: func() time.Time {
		reads++
		return now
	}}}
	for _, tt := range []struct {
		lang          string
		window, delta time.Duration
		want          string
	}{
		{"", 0, 0, "just now"},
		{"zh", 0, 0, "刚刚"},
		{"zh-CN", 0, -time.Microsecond, "1秒前"},
		{"en_US", 0, time.Microsecond, "1 second from now"},
		{"zh_CN", 10 * time.Second, 10*time.Second - time.Microsecond, "刚刚"},
		{"Zh-hans", 10 * time.Second, 10 * time.Second, "10秒后"},
		{"en", 10 * time.Second, -10*time.Second + time.Microsecond, "just now"},
		{"en", 10 * time.Second, -10 * time.Second, "10 seconds ago"},
		{"", 0, time.Minute - time.Microsecond, "59 seconds from now"},
		{"en", 0, -time.Minute, "1 minute ago"},
		{"zh", 0, 2*time.Minute + time.Second, "2分钟后"},
		{"de-DE", 0, -time.Hour, "1 hour ago"},
		{"zh", 0, -(24*time.Hour - time.Microsecond), "23小时前"},
		{"zh", 0, -24 * time.Hour, "1天前"},
		{"en", 0, 7 * 24 * time.Hour, "1 week from now"},
		{"en", 0, -31 * 24 * time.Hour, "4 weeks ago"},
	} {
		f.Locale, f.JustNow = tt.lang, tt.window
		before := reads
		s, err := f.DiffForHumans(carbon.New(now.Add(tt.delta)))
		if err != nil || s != tt.want || reads != before+1 {
			t.Errorf("%+v: got %q, %v, reads=%d", tt, s, err, reads-before)
		}
	}
}

func TestRelativeBoundaries(t *testing.T) {
	now := time.Date(1, 1, 1, 12, 0, 0, 0, time.UTC)
	f := locale.Formatter{Clock: carbon.Clock{NowFunc: func() time.Time { return now }}}
	// The full interval does not fit in a time.Duration.
	last := carbon.New(time.Date(9999, 12, 31, 12, 0, 0, 0, time.UTC))
	if s, err := f.DiffForHumans(last); err != nil || s != "521722 weeks from now" {
		t.Fatal(s, err)
	}
	for _, missing := range []carbon.Time{{}, carbon.New(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))} {
		if s, err := f.DiffForHumans(missing); err == nil || s != "" {
			t.Fatal(s, err)
		}
	}
	f.JustNow = -time.Second
	if s, err := f.DiffForHumans(last); err == nil || s != "" {
		t.Fatal(s, err)
	}
	f.JustNow = 0
	now = time.Time{}
	if s, err := f.DiffForHumans(last); err == nil || s != "" {
		t.Fatal(s, err)
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now = time.Date(2025, 3, 9, 12, 0, 0, 0, loc)
	f.Clock.Location = loc
	if s, err := f.DiffForHumans(carbon.New(now.AddDate(0, 0, -1))); err != nil || s != "23 hours ago" {
		t.Fatal(s, err)
	}
}

func TestConcurrentFormatters(t *testing.T) {
	event := time.Date(2025, 1, 31, 16, 0, 0, 0, time.UTC)
	zh := locale.Formatter{Locale: "zh", Clock: carbon.Clock{
		Location: time.FixedZone("east", 8*3600), NowFunc: func() time.Time { return event.Add(2 * time.Hour) },
	}}
	en := locale.Formatter{Locale: "en", JustNow: 3 * time.Hour, Clock: carbon.Clock{NowFunc: func() time.Time { return event.Add(-time.Hour) }}}
	var wg sync.WaitGroup
	for range 12 {
		for _, tc := range []struct {
			f              locale.Formatter
			relative, date string
		}{
			{zh, "2小时前", "2025年2月1日 星期六"},
			{en, "just now", "January 31, 2025 Friday"},
		} {
			wg.Go(func() {
				for range 40 {
					s, err := tc.f.DiffForHumans(carbon.New(event))
					if err != nil || s != tc.relative {
						t.Errorf("%q, %v", s, err)
						return
					}
					d, err := tc.f.ISOFormat(carbon.New(event), "LL dddd")
					if err != nil || d != tc.date {
						t.Errorf("%q, %v", d, err)
						return
					}
				}
			})
		}
	}
	wg.Wait()
}
