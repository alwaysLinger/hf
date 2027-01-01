package locale

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hyperf/hf/carbon"
)

// ISOFormat renders t in Clock.Location (UTC if nil) without reading the clock.
// Supported tokens are YYYY, MMMM, MM, M, DD, D, dddd, HH, mm, ss, L and LL.
// Use [literal text] to quote ASCII letters. Brackets cannot be nested.
// Missing timestamps, local years outside 1 through 9999, empty or invalid
// UTF-8 patterns, malformed literals and unknown tokens return no partial text.
func (f Formatter) ISOFormat(t carbon.Time, pattern string) (string, error) {
	v, err := f.local(t)
	if err != nil {
		return "", err
	}
	if pattern == "" || !utf8.ValidString(pattern) {
		return "", errors.New("locale: invalid date pattern")
	}
	lang := strings.ToLower(f.Locale)
	var out strings.Builder
	for len(pattern) > 0 {
		c := pattern[0]
		switch {
		case c == '[':
			literal, rest, ok := strings.Cut(pattern[1:], "]")
			if !ok || strings.Contains(literal, "[") {
				return "", errors.New("locale: invalid bracketed literal")
			}
			out.WriteString(literal)
			pattern = rest
		case c == ']':
			return "", errors.New("locale: unexpected closing bracket")
		case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			n := 1
			for n < len(pattern) && pattern[n] == c {
				n++
			}
			part, err := token(v, lang, pattern[:n])
			if err != nil {
				return "", err
			}
			out.WriteString(part)
			pattern = pattern[n:]
		default:
			out.WriteByte(c)
			pattern = pattern[1:]
		}
	}
	return out.String(), nil
}

func token(t time.Time, lang, key string) (string, error) {
	switch key {
	case "L", "LL":
		return t.Format(messages.Get(lang, key, nil)), nil
	case "MMMM":
		return messages.Get(lang, t.Month().String(), nil), nil
	case "dddd":
		return messages.Get(lang, t.Weekday().String(), nil), nil
	}
	layout, ok := map[string]string{
		"YYYY": "2006", "MM": "01", "M": "1", "DD": "02", "D": "2",
		"HH": "15", "mm": "04", "ss": "05",
	}[key]
	if !ok {
		return "", fmt.Errorf("locale: unsupported date token %q", key)
	}
	return t.Format(layout), nil
}
