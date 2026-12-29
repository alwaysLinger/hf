package orders

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/configcenter"
)

// Nacos acknowledges a write before every reader can see it. Wait for an
// independent read of the exact content, or 404 after deleting the test key.
func publishPolicy(t *testing.T, source configcenter.Nacos, body string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	values := url.Values{"dataId": {source.DataID}, "group": {source.Group}, "tenant": {source.Tenant}}
	endpoint := source.URL + "/nacos/v1/cs/configs"
	method := http.MethodPost
	if body == "" {
		method = http.MethodDelete
		endpoint += "?" + values.Encode()
		values = nil
	} else {
		values.Set("type", "json")
		values.Set("content", body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(values.Encode()))
	check(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := source.Client.Do(req)
	check(t, err)
	data, err := io.ReadAll(io.LimitReader(res.Body, 32))
	res.Body.Close()
	check(t, err)
	if res.StatusCode != 200 || string(data) != "true" {
		t.Fatalf("Nacos %s: %s %q", method, res.Status, data)
	}
	for {
		s, err := source.Fetch(ctx)
		if body == "" && errors.Is(err, configcenter.ErrNotFound) {
			return ""
		}
		if body != "" && err == nil && string(s.Data) == body {
			return s.Version
		}
		if err != nil && !errors.Is(err, configcenter.ErrNotFound) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("Nacos %s did not converge: %v", method, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func checkPolicy(t *testing.T, clients [2]*policy, source configcenter.Nacos,
	invoke func(caller int, id string, write bool, wantVersion string, wantAttempts int),
	during func(update func())) {
	t.Helper()
	ctx := t.Context()
	if _, err := source.Fetch(ctx); !errors.Is(err, configcenter.ErrNotFound) {
		t.Fatalf("expected unused Nacos key, got %v", err)
	}
	t.Cleanup(func() { publishPolicy(t, source, "") })
	const v2 = `{"version":"v2","attempts":2}`
	// Rollback and Resume require the Nacos content hashes, not the app's labels.
	apply := func(body string) string {
		t.Helper()
		version := publishPolicy(t, source, body)
		for i, p := range clients {
			changed, err := p.center.Refresh(ctx)
			check(t, err)
			if !changed {
				t.Fatalf("caller %d did not apply %s", i, body)
			}
		}
		return version
	}
	old := apply(`{"version":"v1","attempts":1}`)
	var latest string
	during(func() { latest = apply(v2) })
	for i := range clients {
		invoke(i, fmt.Sprintf("policy-read-%d", i), false, "v2", 2)
		invoke(i, fmt.Sprintf("policy-write-%d", i), true, "v2", 1)
	}
	// Only the configuration client loses connectivity. Discovery and
	// provider traffic still use their original transports.
	func() {
		offline := errors.New("configuration dial failure")
		original := source.Client.Transport
		source.Client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, offline }}
		defer func() { source.Client.Transport = original }()
		for i, p := range clients {
			if changed, err := p.center.Refresh(ctx); changed || !errors.Is(err, offline) {
				t.Fatalf("caller %d offline: %v, %v", i, changed, err)
			}
			invoke(i, fmt.Sprintf("policy-offline-%d", i), false, "v2", 2)
		}
	}()
	for _, bad := range []struct {
		name, body string
		want       error
	}{
		{"invalid", `{"version":"v2","attempts":0}`, configcenter.ErrInvalid},
		{"missing", "", configcenter.ErrNotFound},
	} {
		publishPolicy(t, source, bad.body)
		for i, p := range clients {
			changed, err := p.center.Refresh(ctx)
			s, _ := p.center.Current()
			if changed || !errors.Is(err, bad.want) || s.Version != latest {
				t.Fatalf("caller %d %s: changed=%t version=%s err=%v", i, bad.name, changed, s.Version, err)
			}
			invoke(i, fmt.Sprintf("policy-%s-%d", bad.name, i), false, "v2", 2)
		}
	}
	for i, p := range clients {
		check(t, p.center.Rollback(ctx, latest, old))
		if err := p.center.Resume(ctx, latest); !errors.Is(err, configcenter.ErrConflict) {
			t.Fatalf("stale resume: %v", err)
		}
		if i == 0 {
			// The key is still missing. A real Resume must refetch rather
			// than selecting the v2 already present in local history.
			if err := p.center.Resume(ctx, old); !errors.Is(err, configcenter.ErrNotFound) || !p.center.Pinned() {
				t.Fatalf("resume without a source: %v", err)
			}
			publishPolicy(t, source, v2)
		}
		changed, err := p.center.Refresh(ctx)
		check(t, err)
		if changed || !p.center.Pinned() {
			t.Fatal("rollback lost its pin")
		}
		invoke(i, fmt.Sprintf("policy-pinned-%d", i), false, "v1", 1)
		invoke(1-i, fmt.Sprintf("policy-peer-%d", i), false, "v2", 2)
		check(t, p.center.Resume(ctx, old))
		if p.center.Pinned() {
			t.Fatal("resume left caller pinned")
		}
		invoke(i, fmt.Sprintf("policy-resumed-%d", i), false, "v2", 2)
	}
	t.Log("Nacos: invalid revision and 404 kept v2; each caller pinned v1 independently, rejected a stale resume and recovered v2")
}
