package configcenter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func local(t *testing.T, key string) string {
	t.Helper()
	addr := os.Getenv(key)
	if addr == "" {
		t.Skip("use .github/checks/services/registry-config.sh or .github/checks/services/registry-discovery-nacos.sh")
	}
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Path != "" || u.Fragment != "" {
		t.Fatal("requires disposable loopback instance")
	}
	return addr
}

func freshNacos(t *testing.T) Nacos {
	t.Helper()
	n := Nacos{URL: local(t, "M5_CONFIG_NACOS"), DataID: fmt.Sprintf("m5-%d.json", time.Now().UnixNano()), Group: "M5"}
	if _, err := n.Fetch(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Fatal("expected an unused Nacos key", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		publishNacos(t, ctx, n, "")
	})
	return n
}

// An empty body deletes a test key. Acknowledgement can precede visibility,
// so verify each change independently before asking the Center to refresh.
func publishNacos(t *testing.T, ctx context.Context, n Nacos, data string) {
	t.Helper()
	form := url.Values{"dataId": {n.DataID}, "group": {n.Group}}
	method, endpoint := http.MethodPost, n.URL+"/nacos/v1/cs/configs"
	if data == "" {
		method, endpoint, form = http.MethodDelete, endpoint+"?"+form.Encode(), nil
	} else {
		form.Set("content", data)
		form.Set("type", "json")
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || string(b) != "true" {
		t.Fatalf("%s status=%d err=%v", method, resp.StatusCode, err)
	}
	for {
		s, err := n.Fetch(ctx)
		if data == "" && errors.Is(err, ErrNotFound) || data != "" && err == nil && string(s.Data) == data {
			return
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(80 * time.Millisecond):
		}
	}
}

func liveGroup(t *testing.T, ctx context.Context, app, prev Source, applied *[]string) *Center {
	t.Helper()
	src, err := GroupJSON(JSONPart{Name: "application", Source: app}, JSONPart{Name: "previous", Source: prev})
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewWithHistory(src, func(_ context.Context, s Snapshot) error {
		*applied = append(*applied, string(s.Data))
		return nil
	}, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if changed, err := c.Refresh(ctx); err != nil || changed != want {
			t.Fatal("group refresh", changed, err)
		}
	}
	if !slices.Equal(*applied, []string{`{"application":{"timeout":"100"},"previous":{"timeout":"50"}}`}) {
		t.Fatal("expected one complete application of both partitions", *applied)
	}
	return c
}

func TestLiveNacos(t *testing.T) {
	n := freshNacos(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	seen := []string{}
	c, _ := New(n, func(ctx context.Context, s Snapshot) error {
		if !json.Valid(s.Data) {
			return ErrInvalid
		}
		seen = append(seen, string(s.Data))
		return nil
	})
	for _, v := range []string{`{"weight":1}`, `{"weight":3}`} {
		publishNacos(t, ctx, n, v)
		if changed, err := c.Refresh(ctx); !changed || err != nil {
			t.Fatal("update", changed, err)
		}
		if snap, ok := c.Current(); !ok || string(snap.Data) != v {
			t.Fatal("unexpected snapshot")
		}
		if changed, err := c.Refresh(ctx); changed || err != nil {
			t.Fatalf("duplicate: %v %v", changed, err)
		}
	}
	if len(seen) != 2 {
		t.Fatal(seen)
	}
	t.Log("Nacos HTTP v1: two revisions applied, duplicate reads suppressed")
	t.Run("group", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		app, prev := freshNacos(t), freshNacos(t)
		publishNacos(t, ctx, app, `{"timeout":"100"}`)
		publishNacos(t, ctx, prev, `{"timeout":"50"}`)
		var applied []string
		group := liveGroup(t, ctx, app, prev, &applied)
		publishNacos(t, ctx, app, `{"timeout":"120"}`)
		if changed, err := group.Refresh(ctx); err != nil || !changed || len(applied) != 2 ||
			applied[1] != `{"application":{"timeout":"120"},"previous":{"timeout":"50"}}` {
			t.Fatal("single-part update", err, applied)
		}
		history := group.Versions()
		publishNacos(t, ctx, prev, "")
		publishNacos(t, ctx, app, `{"timeout":"130"}`)
		if changed, err := group.Refresh(ctx); !errors.Is(err, ErrNotFound) || changed {
			t.Fatal("missing partition", changed, err)
		}
		if s, ok := group.Current(); !ok || len(applied) != 2 || string(s.Data) != applied[1] || !slices.Equal(group.Versions(), history) {
			t.Fatal("partial update reached the application or history")
		}
		publishNacos(t, ctx, prev, `{"timeout":"60"}`)
		if changed, err := group.Refresh(ctx); err != nil || !changed || len(applied) != 3 ||
			applied[2] != `{"application":{"timeout":"130"},"previous":{"timeout":"60"}}` {
			t.Fatal("group recovery", err, applied)
		}
	})
}

func TestLiveEtcd(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	prefix := fmt.Sprintf("/m5/%d/", time.Now().UnixNano())
	e := Etcd{URL: local(t, "M5_CONFIG_ETCD"), Key: prefix + "rpc"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	id, err := e.Grant(ctx, 15)
	must(err)
	var applied []Snapshot
	c, err := New(e, func(_ context.Context, s Snapshot) error { applied = append(applied, s); return nil })
	must(err)
	for i := 1; i <= 2; i++ {
		data := []byte(fmt.Sprintf(`{"node":"深圳","weight":%d}`, i))
		must(e.Put(ctx, data, id))
		for _, want := range []bool{true, false} {
			changed, err := c.Refresh(ctx)
			must(err)
			if changed != want {
				t.Fatal(changed, want)
			}
		}
		s, ok := c.Current()
		if !ok || !bytes.Equal(data, s.Data) {
			t.Fatal("snapshot drift")
		}
	}
	if len(applied) != 2 || applied[0].Version == applied[1].Version {
		t.Fatal("revision tracking")
	}
	other := e
	other.Key = prefix + "other"
	must(other.Put(ctx, []byte{255, 0}, id))
	all, err := e.Prefix(ctx, prefix)
	must(err)
	if len(all) != 2 || !bytes.Equal(all[other.Key].Data, []byte{255, 0}) || all[e.Key].Version != applied[1].Version {
		t.Fatal("range mismatch")
	}
	if php := os.Getenv("M5_CONFIG_PHP"); php != "" {
		b, err := request(ctx, e.Client, e.URL, "/v3/kv/range", nil, map[string][]byte{"key": []byte(e.Key)}, 5*time.Second)
		must(err)
		path, err := filepath.Abs("../.github/checks/services/config-interop.php")
		must(err)
		cmd := exec.CommandContext(ctx, php, path)
		cmd.Stdin = bytes.NewReader(b)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		t.Log(strings.TrimSpace(string(out)))
	}
	must(e.Revoke(ctx, id))
	if _, err := c.Refresh(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing after revoke: %v", err)
	}
	if s, ok := c.Current(); !ok || s.Version != applied[1].Version {
		t.Fatal("lost last good data")
	}
	all, err = e.Prefix(ctx, prefix)
	must(err)
	if len(all) != 0 {
		t.Fatal("revoke left stale keys")
	}
	t.Log("etcd: grant, put, exact read, binary prefix count=2, mod_revision changed, revoke count=0, last good kept")
}

// Test-only session adapter. Parse controlled, single-line JSON from the
// official CLI's get -s output. This is deliberately not a general wire codec.
func TestLiveZooKeeper(t *testing.T) {
	address := strings.TrimPrefix(local(t, "M5_CONFIG_ZK"), "http://")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cli := func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "java", append([]string{"-Xmx96m", "-XX:ActiveProcessorCount=2", "-cp", os.Getenv("M5_CONFIG_ZK_LIBS"), "org.apache.zookeeper.ZooKeeperMain", "-server", address}, args...)...)
		return cmd.Output()
	}
	path := fmt.Sprintf("/m5-%d", time.Now().UnixNano())
	z := ZooKeeper{Path: path, Get: func(ctx context.Context, key string) ([]byte, int64, error) {
		data, err := cli(ctx, "get", "-s", key)
		if err != nil {
			return nil, 0, err
		}
		var value []byte
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.HasPrefix(line, "{") {
				value = []byte(line)
			}
			if s, ok := strings.CutPrefix(line, "mZxid = "); ok {
				id, err := strconv.ParseInt(s, 0, 64)
				return value, id, err
			}
		}
		return nil, 0, ErrInvalid
	}}
	var calls int
	c, _ := New(z, func(context.Context, Snapshot) error { calls++; return nil })
	for idx, op := range []string{"create", "set"} {
		data := fmt.Sprintf(`{"weight":%d}`, idx)
		if _, err := cli(ctx, op, path, data); err != nil {
			t.Fatal(err)
		}
		if changed, err := c.Refresh(ctx); err != nil || !changed {
			t.Fatal(err, changed)
		}
		if s, ok := c.Current(); !ok || string(s.Data) != data {
			t.Fatal(s)
		}
	}
	if changed, err := c.Refresh(ctx); err != nil || changed || calls != 2 {
		t.Fatal(err, changed, calls)
	}
	t.Log("ZooKeeper: Java CLI get -s adapter, create + set, two mzxid versions, duplicate ignored")
}

type apolloTransport func(*http.Request) (*http.Response, error)

func (f apolloTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLiveApollo(t *testing.T) {
	a := Apollo{URL: local(t, "M5_CONFIG_APOLLO"), AppID: "SampleApp", Cluster: "default", Namespace: "application", IP: "127.0.0.1"}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	applied := 0
	center, _ := New(a, func(ctx context.Context, s Snapshot) error {
		if string(s.Data) != `{"timeout":"100"}` {
			return ErrInvalid
		}
		applied++
		return nil
	})
	if changed, err := center.Refresh(ctx); err != nil || !changed {
		t.Fatal(changed, err)
	}
	s, _ := center.Current()
	if _, err := a.fetchAfter(ctx, s.Version); !errors.Is(err, errUnchanged) {
		t.Fatal("expected 304", err)
	}
	if changed, err := center.Refresh(ctx); err != nil || changed || applied != 1 {
		t.Fatal(changed, err, applied)
	}
	next, err := a.Wait(ctx, -1)
	if err != nil || next < 1 {
		t.Fatal(next, err)
	}
	t.Logf("Apollo Config Service: 200, 304, applied once, notification -1 -> %d", next)
	t.Run("group", func(t *testing.T) {
		prev := a
		prev.Namespace = "previous"
		var applied []string
		liveGroup(t, ctx, a, prev, &applied)
	})
	t.Run("run", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		const configPath = "/configs/SampleApp/default/application"
		const waitPath = "/notifications/v2"
		notice := func(id int64) string {
			return fmt.Sprintf(`[{"namespaceName":"application","notificationId":%d}]`, id)
		}
		type exchange struct {
			path, release, notifications string
			status                       int
		}
		var calls []exchange
		src := a
		src.Client = &http.Client{Transport: apolloTransport(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query()
			call := exchange{path: r.URL.Path, release: q.Get("releaseKey"), notifications: q.Get("notifications")}
			if call.path == waitPath && call.notifications == notice(next) {
				// Stop only after the acknowledged cursor has gone onto the wire.
				r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
					WroteRequest: func(info httptrace.WroteRequestInfo) {
						if info.Err == nil {
							cancel()
						}
					},
				}))
			}
			res, err := http.DefaultTransport.RoundTrip(r)
			if res != nil {
				call.status = res.StatusCode
			}
			calls = append(calls, call)
			return res, err
		})}
		count := 0
		c, err := New(src, func(_ context.Context, got Snapshot) error {
			count++
			if got.Version != s.Version || !bytes.Equal(got.Data, s.Data) {
				return ErrInvalid
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = c.RunApollo(ctx, 50*time.Millisecond, func(err error) { t.Error(err) })
		want := []exchange{
			{configPath, "", "", 200},
			{waitPath, "", notice(-1), 200},
			{configPath, s.Version, "", 304},
			{waitPath, "", notice(next), 0},
		}
		if !errors.Is(err, context.Canceled) || count != 1 || !slices.Equal(calls, want) {
			t.Fatalf("loop exit %v, applied %d, exchanges %+v", err, count, calls)
		}
		t.Logf("Apollo: accepted %s once, notification -1 -> %d, conditional 304, next wait canceled", s.Version, next)
	})
}
