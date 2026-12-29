package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Runtime is the validated, per-application HTTP and shutdown configuration.
// An explicit "serve HOST:PORT" overrides HTTPAddr for that invocation only.
type Runtime struct {
	HTTPAddr      string
	MaxJSONBytes  int
	ShutdownGrace time.Duration
}

// LoadRuntime reads only the three documented runtime environment variables.
// Pass nil for lookup to ignore the environment. It never modifies r and never
// includes a configuration value in an error.
func LoadRuntime(r *Repository, lookup func(string) (string, bool)) (Runtime, error) {
	if r == nil {
		return Runtime{}, errors.New("config: missing repository")
	}
	// A literal dotted key is different from a nested path in Repository.
	// Reject it instead of silently binding the default listener.
	r.mu.RLock()
	for _, key := range []string{"http.addr", "http.max_json_bytes", "shutdown.grace"} {
		if _, ok := r.root[key]; ok {
			r.mu.RUnlock()
			return Runtime{}, fmt.Errorf("config: %s requires a nested map", key)
		}
	}
	r.mu.RUnlock()
	for _, group := range []string{"http", "shutdown"} {
		if _, ok := r.Get(group, map[string]any{}).(map[string]any); !ok {
			return Runtime{}, fmt.Errorf("config: %s must be an object", group)
		}
	}
	get := func(key, env string, fallback any) (any, string) {
		if lookup != nil {
			if raw, ok := lookup(env); ok {
				return raw, env
			}
		}
		return r.Get(key, fallback), key
	}
	raw, source := get("http.addr", "HF_HTTP_ADDR", "127.0.0.1:19503")
	addr, ok := raw.(string)
	if !ok || ValidateHTTPAddr(addr) != nil {
		return Runtime{}, fmt.Errorf("config: %s requires host:port with a numeric port", source)
	}

	raw, source = get("http.max_json_bytes", "HF_HTTP_MAX_JSON_BYTES", 1<<20)
	limit, _ := raw.(int)
	if source == "HF_HTTP_MAX_JSON_BYTES" {
		n, err := strconv.ParseUint(raw.(string), 10, strconv.IntSize-1)
		if err == nil {
			limit = int(n)
		}
	}
	if limit <= 0 {
		return Runtime{}, fmt.Errorf("config: %s must be a positive integer", source)
	}

	raw, source = get("shutdown.grace", "HF_SHUTDOWN_GRACE", 3*time.Second)
	grace, _ := raw.(time.Duration)
	if v, ok := raw.(string); ok {
		grace, _ = time.ParseDuration(v)
	}
	if grace <= 0 {
		return Runtime{}, fmt.Errorf("config: %s requires a positive duration", source)
	}
	if _, err := r.DrainDelay(grace); err != nil {
		return Runtime{}, err
	}
	return Runtime{HTTPAddr: addr, MaxJSONBytes: limit, ShutdownGrace: grace}, nil
}

// ValidateHTTPAddr checks host and numeric port syntax without a DNS lookup.
func ValidateHTTPAddr(addr string) error {
	invalid := errors.New("config: expected host:port with a numeric port")

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return invalid
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return invalid
	}
	if host == "" { // explicit wildcard bind
		return nil
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	// Validate hostnames without performing DNS lookups during application build.
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return invalid
	}
	for _, part := range strings.Split(host, ".") {
		if part == "" || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return invalid
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return invalid
			}
		}
	}
	return nil
}
