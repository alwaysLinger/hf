// Package translation provides immutable dictionaries with per-call language selection.
package translation

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Catalog struct {
	lines    map[string]map[string]string
	fallback string
}

func New(fallback string, lines map[string]map[string]string) *Catalog {
	c := &Catalog{fallback: fallback, lines: make(map[string]map[string]string, len(lines))}
	for locale, messages := range lines {
		c.lines[locale] = maps.Clone(messages)
	}
	return c
}

// FromJSON imports a locale -> group -> message tree exported as JSON.
// Both flat keys and nested objects are accepted. Colliding paths are rejected.
func FromJSON(fallback string, data []byte) (*Catalog, error) {
	var tree map[string]map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, err
	}
	if len(tree) == 0 {
		return nil, fmt.Errorf("translation: no locales")
	}
	lines := map[string]map[string]string{}
	for locale, groups := range tree {
		if locale == "" || groups == nil {
			return nil, fmt.Errorf("translation: invalid locale %q", locale)
		}
		lines[locale] = map[string]string{}
		if err := flatten(lines[locale], "", groups, 0); err != nil {
			return nil, err
		}
	}
	return New(fallback, lines), nil
}

func flatten(dst map[string]string, prefix string, group map[string]any, depth int) error {
	if depth > 32 {
		return fmt.Errorf("translation: nesting exceeds 32")
	}
	for name, v := range group {
		if name == "" {
			return fmt.Errorf("translation: empty key")
		}
		key := prefix + name
		switch x := v.(type) {
		case string:
			if _, ok := dst[key]; ok {
				return fmt.Errorf("translation: duplicate path %q", key)
			}
			dst[key] = x
		case map[string]any:
			if err := flatten(dst, key+".", x, depth+1); err != nil {
				return err
			}
		default:
			return fmt.Errorf("translation: %q must be text or an object", key)
		}
	}
	return nil
}

func (c *Catalog) find(locale, key string) (string, string, bool) {
	for _, lang := range []string{locale, language(locale), c.fallback} {
		if line, ok := c.lines[lang][key]; ok {
			return line, lang, true
		}
	}
	return key, "", false
}

func language(locale string) string {
	if i := strings.IndexAny(locale, "-_"); i >= 0 {
		return locale[:i]
	}
	return locale
}

func (c *Catalog) Get(locale, key string, vars map[string]string) string {
	line, _, ok := c.find(locale, key)
	if !ok {
		return key
	}
	return replace(line, vars)
}

var placeholder = regexp.MustCompile(`:[a-zA-Z_][a-zA-Z0-9_]*`)

func replace(line string, vars map[string]string) string {
	if len(vars) == 0 {
		return line
	}
	return placeholder.ReplaceAllStringFunc(line, func(token string) string {
		key := token[1:]
		if v, ok := vars[key]; ok {
			return v
		}
		v, ok := vars[strings.ToLower(key)]
		if !ok {
			return token
		}
		if key == strings.ToUpper(key) {
			return strings.ToUpper(v)
		}
		if key[0] >= 'A' && key[0] <= 'Z' && key[1:] == strings.ToLower(key[1:]) {
			r, n := utf8.DecodeRuneInString(v)
			if n > 0 {
				return string(unicode.ToUpper(r)) + v[n:]
			}
			return ""
		}
		return token
	})
}

// Choice uses explicit {n}, [min,max] or [min,*] alternatives before
// ordinary singular/plural forms. Locale is taken from the resolved dictionary.
func (c *Catalog) Choice(locale, key string, count int, vars map[string]string) string {
	line, lang, ok := c.find(locale, key)
	if !ok {
		return key
	}
	args := make(map[string]string, len(vars)+1)
	maps.Copy(args, vars)
	args["count"] = strconv.Itoa(count)
	parts := strings.Split(line, "|")
	for i, s := range parts {
		s = strings.TrimSpace(s)
		if cond := condition.FindStringSubmatch(s); cond != nil {
			s = strings.TrimSpace(s[len(cond[0]):])
			if matches(cond, count) {
				return replace(s, args)
			}
		}
		parts[i] = s
	}
	idx := 0
	if count != 1 && len(parts) > 1 {
		switch language(lang) {
		case "zh", "ja", "ko":
		default:
			idx = 1
		}
	}
	return replace(parts[idx], args)
}

var condition = regexp.MustCompile(`^(?:\{(-?[0-9]+)\}|\[(-?[0-9]+|\*),\s*(-?[0-9]+|\*)\])`)

func matches(cond []string, n int) bool {
	if cond[1] != "" {
		value, err := strconv.Atoi(cond[1])
		return err == nil && n == value
	}
	min, loErr := strconv.Atoi(cond[2])
	max, hiErr := strconv.Atoi(cond[3])
	return (cond[2] == "*" || loErr == nil && n >= min) && (cond[3] == "*" || hiErr == nil && n <= max)
}
