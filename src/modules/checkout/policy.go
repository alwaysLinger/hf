package checkout

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/huangdijia/hyperf-go/src/configcenter"
	"github.com/huangdijia/hyperf-go/src/rpc"
	"github.com/huangdijia/hyperf-go/src/telemetry"
)

var errBadPolicy = errors.New("observe: invalid receipt policy")

type receiptPolicy struct {
	enabled bool
	timeout time.Duration
	version string
}

type policies struct {
	center   *configcenter.Center
	active   atomic.Pointer[receiptPolicy]
	token    string
	interval time.Duration
}

func policySource(kind, location string) (configcenter.Source, error) {
	if location == "" {
		return nil, errors.New("set HF_POLICY_SOURCE to the file name or configuration server URL")
	}
	switch kind {
	case "file", "":
		return configcenter.File{Path: location}, nil
	case "etcd":
		return configcenter.Etcd{URL: location, Key: "/hyperf/receipts"}, nil
	case "nacos":
		return configcenter.Nacos{URL: location, DataID: "receipts.json", Group: "DEFAULT_GROUP"}, nil
	case "apollo":
		return configcenter.Apollo{URL: location, AppID: "shop", Cluster: "default", Namespace: "receipts"}, nil
	default:
		return nil, configcenter.ErrInvalid
	}
}

// A namespace may contain native JSON scalars or Apollo-style strings.
// Accept an exact two-field schema; a rejected candidate never becomes visible.
func parsePolicy(s configcenter.Snapshot) (*receiptPolicy, error) {
	fields, err := rpc.Object(s.Data)
	if err != nil || len(fields) != 2 {
		return nil, configcenter.ErrInvalid
	}
	scalar := func(name string) string {
		v := fields[name]
		if len(v) > 0 && v[0] == '"' {
			var str string
			if json.Unmarshal(v, &str) == nil {
				return str
			}
		}
		return string(v)
	}
	enabled, ms := scalar("enabled"), scalar("timeout_ms")
	n, err := strconv.Atoi(ms)
	if err != nil || n < 50 || n > 1500 || strconv.Itoa(n) != ms || (enabled != "true" && enabled != "false") {
		return nil, configcenter.ErrInvalid
	}
	return &receiptPolicy{enabled == "true", time.Duration(n) * time.Millisecond, s.Version}, nil
}

func loadPolicies(ctx context.Context, r *telemetry.Recorder) (*policies, error) {
	src, err := policySource(os.Getenv("HF_POLICY_KIND"), os.Getenv("HF_POLICY_SOURCE"))
	if err != nil {
		return nil, err
	}
	p := &policies{token: os.Getenv("HF_POLICY_TOKEN"), interval: 2 * time.Second}
	if _, local := src.(configcenter.File); local {
		p.interval = 200 * time.Millisecond
	}
	p.center, err = configcenter.NewWithHistory(src, func(ctx context.Context, s configcenter.Snapshot) error {
		_, end := r.Begin(ctx, "config", "apply")
		v, e := parsePolicy(s)
		if e != nil {
			end("error")
			return errBadPolicy
		}
		p.active.Store(v)
		end("ok")
		return nil
	}, 8)
	if err != nil {
		return nil, err
	}
	if _, err = p.center.Refresh(ctx); err != nil {
		return nil, errors.New("observe: cannot load an initial valid receipt policy")
	}
	return p, nil
}

// The local operator endpoint is disabled without an explicit token. The
// caller supplies the expected current version even when resuming.
func (p *policies) control(w http.ResponseWriter, r *http.Request) {
	if len(p.token) < 32 {
		http.NotFound(w, r)
		return
	}
	if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+p.token)) != 1 {
		http.Error(w, "Forbidden", 403)
		return
	}
	if r.Method == http.MethodPost {
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
		fields, err := rpc.Object(body)
		var expected, target string
		if e != nil || err != nil || json.Unmarshal(fields["expected"], &expected) != nil || expected == "" {
			http.Error(w, "Expected a version", 400)
			return
		}
		switch {
		case len(fields) == 2 && json.Unmarshal(fields["rollback"], &target) == nil && target != "":
			err = p.center.Rollback(r.Context(), expected, target)
		case len(fields) == 2 && string(fields["resume"]) == "true":
			err = p.center.Resume(r.Context(), expected)
		default:
			http.Error(w, "Invalid action", 400)
			return
		}
		if err != nil {
			if errors.Is(err, configcenter.ErrConflict) || (target != "" && errors.Is(err, configcenter.ErrNotFound)) {
				http.Error(w, "Version conflict", 409)
			} else {
				http.Error(w, "Policy unavailable", 503)
			}
			return
		}
	} else if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	versions, pinned := p.center.Status()
	_ = json.NewEncoder(w).Encode(map[string]any{"versions": versions, "pinned": pinned})
}
