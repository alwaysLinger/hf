// Package locale formats Carbon timestamps in English and Simplified Chinese.
// It keeps language, clock and display policy local to each formatter.
package locale

import (
	"errors"
	"strings"
	"time"

	"github.com/hyperf/hf/carbon"
	"github.com/hyperf/hf/translation"
)

// Formatter uses English and UTC by default. Language tags are case-insensitive.
// The zh language selects Simplified Chinese. Unknown languages use English.
// A shared formatter requires a concurrency-safe Clock.NowFunc.
type Formatter struct {
	Locale string
	Clock  carbon.Clock
	// JustNow is an exclusive, nonnegative window on either side of now.
	// Zero only labels equal timestamps as the present.
	JustNow time.Duration
}

var messages = translation.New("en", map[string]map[string]string{
	"en": {
		"now": "just now", "past": ":amount ago", "future": ":amount from now",
		"second": ":count second|:count seconds",
		"minute": ":count minute|:count minutes",
		"hour":   ":count hour|:count hours",
		"day":    ":count day|:count days",
		"week":   ":count week|:count weeks",
		"L":      "01/02/2006",
		"LL":     "January 2, 2006",
	},
	"zh": {
		"now": "刚刚", "past": ":amount前", "future": ":amount后",
		"second": ":count秒", "minute": ":count分钟", "hour": ":count小时",
		"day": ":count天", "week": ":count周",
		"L": "2006/01/02", "LL": "2006年1月2日",
		"January": "一月", "February": "二月", "March": "三月", "April": "四月",
		"May": "五月", "June": "六月", "July": "七月", "August": "八月",
		"September": "九月", "October": "十月", "November": "十一月", "December": "十二月",
		"Sunday": "星期日", "Monday": "星期一", "Tuesday": "星期二", "Wednesday": "星期三",
		"Thursday": "星期四", "Friday": "星期五", "Saturday": "星期六",
	},
})

func (f Formatter) local(t carbon.Time) (time.Time, error) {
	loc := f.Clock.Location
	if loc == nil {
		loc = time.UTC
	}
	v := t.In(loc).Truncate(time.Microsecond)
	if v.IsZero() || v.Year() < 1 || v.Year() > 9999 {
		return time.Time{}, errors.New("locale: missing timestamp or local year outside 1 through 9999")
	}
	return v, nil
}

// DiffForHumans compares t with one clock reading at microsecond precision.
// It uses the largest whole elapsed unit from seconds to weeks, with a minimum
// of one second outside JustNow. A day is 24 hours and a week is seven days.
// Missing timestamps, local years outside 1 through 9999 and negative windows fail.
func (f Formatter) DiffForHumans(t carbon.Time) (string, error) {
	if f.JustNow < 0 {
		return "", errors.New("locale: negative JustNow window")
	}
	start, err := f.local(t)
	if err != nil {
		return "", err
	}
	end, err := f.local(f.Clock.Now())
	if err != nil {
		return "", err
	}
	direction := "past"
	if start.After(end) {
		start, end = end, start
		direction = "future"
	}
	lang := strings.ToLower(f.Locale)
	if start.Equal(end) || end.Sub(start) < f.JustNow {
		return messages.Get(lang, "now", nil), nil
	}

	// Unix seconds cover the full supported calendar, unlike time.Duration.
	seconds := end.Unix() - start.Unix()
	if end.Nanosecond() < start.Nanosecond() {
		seconds--
	}
	unit, count := "second", max(seconds, 1)
	for _, scale := range [...]struct {
		name    string
		seconds int64
	}{
		{"week", 7 * 24 * 60 * 60}, {"day", 24 * 60 * 60}, {"hour", 60 * 60}, {"minute", 60},
	} {
		if seconds >= scale.seconds {
			unit, count = scale.name, seconds/scale.seconds
			break
		}
	}
	amount := messages.Choice(lang, unit, int(count), nil)
	return messages.Get(lang, direction, map[string]string{"amount": amount}), nil
}
