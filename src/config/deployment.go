package config

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

var errSecret = errors.New("config: missing or invalid mounted secret")

// A profile opts into mounted secrets by listing dotted, empty string
// placeholders. Only declared files are opened. A failed load discards the
// entire new profile and never modifies the caller's defaults.
func mountSecrets(values map[string]any, lookup func(string) (string, bool)) error {
	raw, present := values["hf_deployment"]
	if !present {
		return nil
	}
	opts, ok := raw.(map[string]any)
	keys, valid := opts["secret_files"].([]any)
	if !ok || len(opts) != 3 || !valid || len(keys) > 64 || opts["drain_delay"] == nil || opts["termination_grace"] == nil {
		return errors.New("config: hf_deployment expects drain_delay, termination_grace and up to 64 secret_files")
	}
	if len(keys) == 0 {
		return nil
	}
	if lookup == nil {
		return errSecret
	}
	dir, ok := lookup("HF_SECRETS_DIR")
	if !ok || !filepath.IsAbs(dir) {
		return errors.New("config: secret_files requires absolute HF_SECRETS_DIR")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errSecret
	}
	defer root.Close()
	for _, key := range keys {
		name, ok := key.(string)
		if !ok || len(name) > 255 {
			return errSecret
		}
		parts := strings.Split(name, ".")
		if parts[0] == "hf_deployment" || len(parts) > profileDepth {
			return errSecret
		}
		for _, part := range parts {
			if !profileKey.MatchString(part) {
				return errSecret
			}
		}
		obj := values
		for _, part := range parts[:len(parts)-1] {
			obj, ok = obj[part].(map[string]any)
			if !ok {
				return errSecret
			}
		}
		leaf := parts[len(parts)-1]
		// Reject even an explicitly empty override, to avoid two sources of truth.
		env := "HF_CFG__" + strings.ToUpper(strings.Join(parts, "__"))
		if _, set := lookup(env); set || obj[leaf] != "" {
			return errors.New("config: each secret must have a unique empty string placeholder with no environment override")
		}
		value, err := readSecret(root, name)
		if err != nil {
			return err
		}
		obj[leaf] = value
	}
	return nil
}

func readSecret(root *os.Root, name string) (string, error) {
	const limit = 64 << 10
	// Follow projected-volume links only within the configured root.
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", errSecret
	}
	f, err := root.Open(name)
	if err != nil {
		return "", errSecret
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return "", errSecret
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(raw) > limit || !utf8.Valid(raw) {
		return "", errSecret
	}
	if bytes.HasSuffix(raw, []byte("\n")) {
		raw = bytes.TrimSuffix(raw[:len(raw)-1], []byte("\r"))
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.ContainsAny(raw, "\x00\r\n") {
		return "", errSecret
	}
	return string(raw), nil
}

// DrainDelay returns zero for profiles without hf_deployment. The deployment
// budget includes the drain delay, HTTP grace and stop hook grace.
// Reserve additional time for cleanup and process supervision.
func (r *Repository) DrainDelay(grace time.Duration) (time.Duration, error) {
	if r == nil || grace <= 0 {
		return 0, errors.New("config: missing repository or invalid shutdown grace")
	}
	if !r.Has("hf_deployment") {
		return 0, nil
	}
	delay, _ := r.Get("hf_deployment.drain_delay", nil).(string)
	total, _ := r.Get("hf_deployment.termination_grace", nil).(string)
	d, e1 := time.ParseDuration(delay)
	t, e2 := time.ParseDuration(total)
	if e1 != nil || e2 != nil || d < 0 || t <= grace || t-grace <= grace || d >= t-grace-grace {
		return 0, errors.New("config: require nonnegative drain_delay and drain_delay + 2*shutdown.grace < termination_grace")
	}
	return d, nil
}
