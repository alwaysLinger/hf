package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	profileBytes = 1 << 20
	profileDepth = 32
)

var (
	profileName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	// One underscore joins words. Two underscores separate path segments.
	profileKey     = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	errProfileJSON = errors.New("invalid JSON configuration")
)

// LoadProfile overlays app.json and <env>.json in a trusted directory onto a
// private copy of defaults. A non-nil lookup can override existing scalar
// leaves, e.g. HF_CFG__APP__NAME. The caller selects the directory and profile.
// Profiles declaring hf_deployment may load named files via HF_SECRETS_DIR.
// This step precedes LoadRuntime, which still owns the runtime overrides.
func LoadProfile(defaults map[string]any, dir, env string, lookup func(string) (string, bool)) (map[string]any, error) {
	return LoadProfileWithComponents(defaults, dir, env, lookup)
}

// LoadProfileWithComponents reads optional files for active component mounts
// after app.json, before the environment profile, overrides and secret files.
// Each file contains only the object below its declared mount.
func LoadProfileWithComponents(defaults map[string]any, dir, env string, lookup func(string) (string, bool), mounts ...string) (map[string]any, error) {
	if dir == "" {
		dir = "config"
	}
	if env == "" {
		env = "local"
	}
	if env == "app" || !profileName.MatchString(env) {
		return nil, errors.New("config: invalid HF_ENV")
	}
	budget := 1 << 16
	if !validDefaults(defaults, 0, &budget) {
		return nil, errors.New("config: invalid profile defaults")
	}
	values := clone(defaults).(map[string]any)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("config: cannot open profile directory")
	}
	defer root.Close()
	for _, name := range []string{"app", env} {
		layer, err := readProfile(root, name+".json")
		if err != nil {
			return nil, fmt.Errorf("config: %s.json: %w", name, err)
		}
		mergeProfile(values, layer)
		if name == "app" && len(mounts) != 0 {
			if err := loadMounts(root, values, mounts); err != nil {
				return nil, err
			}
		}
	}
	if lookup != nil {
		if err := overrideProfile(values, "HF_CFG", lookup); err != nil {
			return nil, err
		}
	}
	if err := mountSecrets(values, lookup); err != nil {
		return nil, err
	}
	return values, nil
}

// Check depth and total visits before cloning defaults. This also bounds
// expansion of cycles and trees containing references to shared subtrees.
func validDefaults(v any, depth int, budget *int) bool {
	*budget--
	if depth > profileDepth || *budget < 0 {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		for key, value := range x {
			if !profileKey.MatchString(key) || !validDefaults(value, depth+1, budget) {
				return false
			}
		}
	case []any:
		for _, value := range x {
			if !validDefaults(value, depth+1, budget) {
				return false
			}
		}
	case nil, bool, string, int, int8, int16, int32, int64, float32, float64, time.Duration:
	default:
		return false
	}
	return true
}

func readProfile(root *os.Root, name string) (map[string]any, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	if info.Size() > profileBytes {
		return nil, errors.New("file exceeds 1 MiB")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errors.New("cannot open file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("profile changed during open")
	}
	b, err := io.ReadAll(io.LimitReader(f, profileBytes+1))
	if err != nil || len(b) > profileBytes {
		return nil, errors.New("unable to read profile within 1 MiB")
	}
	return ParseProfile(b)
}

// ParseProfile validates an isolated, bounded JSON configuration object.
// Duplicate keys and trailing data are rejected without quoting input.
func ParseProfile(b []byte) (map[string]any, error) {
	if len(b) > profileBytes || !utf8.Valid(b) {
		return nil, errProfileJSON
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	value, err := profileValue(d, 0)
	if err != nil {
		return nil, err
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("expected a JSON object")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected trailing data")
	}
	return obj, nil
}

// Token decoding lets us reject duplicate keys before a map loses them.
// Decoder and conversion errors can contain user data. Do not propagate them.
func profileValue(d *json.Decoder, depth int) (any, error) {
	if depth > profileDepth {
		return nil, errors.New("profile too deep")
	}
	t, err := d.Token()
	if err != nil {
		return nil, errProfileJSON
	}
	switch v := t.(type) {
	case json.Delim:
		var value any
		switch v {
		case '{':
			obj := map[string]any{}
			for d.More() {
				key, e := d.Token()
				k, ok := key.(string)
				if e != nil || !ok || !profileKey.MatchString(k) {
					return nil, errors.New("expected lowercase snake_case key")
				}
				if _, exists := obj[k]; exists {
					return nil, errors.New("duplicate JSON key")
				}
				child, e := profileValue(d, depth+1)
				if e != nil {
					return nil, e
				}
				obj[k] = child
			}
			value = obj
		case '[':
			list := []any{}
			for d.More() {
				child, e := profileValue(d, depth+1)
				if e != nil {
					return nil, e
				}
				list = append(list, child)
			}
			value = list
		default:
			return nil, errProfileJSON
		}
		if _, err = d.Token(); err != nil {
			return nil, errProfileJSON
		}
		return value, nil
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			n, e := v.Float64()
			if e != nil || math.IsInf(n, 0) {
				return nil, errors.New("decimal out of range")
			}
			return n, nil
		}
		n, e := strconv.Atoi(string(v))
		if e != nil {
			return nil, errors.New("integer out of range")
		}
		return n, nil
	default:
		return t, nil
	}
}

// Objects merge recursively. Everything else, including an array or explicit
// null, replaces the previous value in one operation.
func mergeProfile(dst, src map[string]any) {
	for k, v := range src {
		base, bok := dst[k].(map[string]any)
		overlay, ook := v.(map[string]any)
		if bok && ook {
			mergeProfile(base, overlay)
		} else {
			dst[k] = v
		}
	}
}

func overrideProfile(dst map[string]any, prefix string, lookup func(string) (string, bool)) error {
	for _, key := range slices.Sorted(maps.Keys(dst)) {
		name := prefix + "__" + strings.ToUpper(key)
		switch value := dst[key].(type) {
		case map[string]any:
			if err := overrideProfile(value, name, lookup); err != nil {
				return err
			}
		case []any, nil:
			continue
		default:
			if raw, found := lookup(name); found {
				typed, ok := profileScalar(value, raw)
				if !ok {
					return fmt.Errorf("config: %s requires %T", name, value)
				}
				dst[key] = typed
			}
		}
	}
	return nil
}

func profileScalar(prototype any, raw string) (any, bool) {
	switch prototype.(type) {
	case string:
		return raw, utf8.ValidString(raw)
	case bool:
		return raw == "true", raw == "true" || raw == "false"
	case time.Duration:
		v, err := time.ParseDuration(raw)
		return v, err == nil
	}
	t := reflect.TypeOf(prototype)
	switch t.Kind() {
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(raw, t.Bits())
		if err != nil || !json.Valid([]byte(raw)) {
			return nil, false
		}
		return reflect.ValueOf(v).Convert(t).Interface(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := strconv.ParseInt(raw, 10, t.Bits())
		if err != nil || strconv.FormatInt(v, 10) != raw {
			return nil, false
		}
		return reflect.ValueOf(v).Convert(t).Interface(), true
	}
	return nil, false
}
