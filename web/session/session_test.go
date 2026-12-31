package session

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/web"
	"github.com/redis/go-redis/v9"
)

type stub struct {
	redis.Cmdable
	raw string
	err error
}

func (s stub) Get(context.Context, string) *redis.StringCmd {
	return redis.NewStringResult(s.raw, s.err)
}
func (s stub) Eval(context.Context, string, []string, ...any) *redis.Cmd {
	return redis.NewCmdResult(int64(1), s.err)
}

func request(ctx context.Context, id string) *http.Request {
	r := httptest.NewRequestWithContext(ctx, "GET", "https://example.org/", nil)
	if id != "" {
		r.AddCookie(&http.Cookie{Name: "hf_session", Value: id})
	}
	return r
}
func TestCookieAndBackendFailures(t *testing.T) {
	ctx := t.Context()
	opt := Options{Namespace: "m8", TTL: time.Minute}
	for _, bad := range []Options{{TTL: time.Minute}, {Namespace: "bad:name", TTL: time.Minute}, {Namespace: "m8", TTL: time.Millisecond}, {Namespace: "m8", Name: "__Host-sid", TTL: time.Second, InsecureHTTP: true}} {
		if _, err := New(stub{}, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	m, err := New(stub{}, opt)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Load(request(ctx, "invalid"))
	if err != nil || !validID.MatchString(s.ID()) {
		t.Fatal(err)
	}
	s.Set("n", "令牌")
	s.Now("only", "yes")
	s.Flash("n", "new")
	if v, _ := s.Get("n"); v != "new" {
		t.Fatal(v)
	}
	w := httptest.NewRecorder()
	if err = s.Save(ctx, w); err != nil {
		t.Fatal(err)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.MaxAge != 60 || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode || cookie.Value != s.ID() {
		t.Fatal("cookie policy")
	}
	if !errors.Is(s.Invalidate(ctx, w), ErrClosed) {
		t.Fatal("committed twice")
	}
	id := newID()
	r := request(ctx, id)
	if _, err = m.Load(r); !errors.Is(err, errData) {
		t.Fatal("bad data accepted", err)
	}
	r.AddCookie(&http.Cookie{Name: "hf_session", Value: newID()})
	if _, err = m.Load(r); err == nil {
		t.Fatal("duplicate cookie accepted")
	}
	missing, _ := New(stub{err: redis.Nil}, opt)
	if s, e := missing.Load(request(ctx, id)); e != nil || s.ID() == id {
		t.Fatal("unknown ID reused", e)
	}
	failed := errors.New("unavailable")
	unavailable, _ := New(stub{err: failed}, opt)
	if _, e := unavailable.Load(request(ctx, id)); !errors.Is(e, failed) {
		t.Fatal(e)
	}
	s, _ = unavailable.Load(request(ctx, ""))
	w = httptest.NewRecorder()
	s.Set("big", strings.Repeat("a", maxBytes))
	if !errors.Is(s.Save(ctx, w), errData) {
		t.Fatal("oversized record accepted")
	}
	s.Delete("big")
	if !errors.Is(s.Save(ctx, w), failed) || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("failed commit sent cookie")
	}
}

func TestStoredFieldTypes(t *testing.T) {
	req := request(t.Context(), newID())
	load := func(raw string) (*Session, error) {
		m, err := New(stub{raw: raw}, Options{Namespace: "fields", TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return m.Load(req)
	}
	for _, raw := range []string{
		`{"v":"x","values":{"user":null},"flash":{}}`,
		`{"v":"x","values":{},"flash":{"notice":null}}`,
		`{"v":"x","values":null,"flash":{}}`,
		`{"v":"x","values":{},"flash":null}`,
		`{"v":"x","values":{"user":true},"flash":{}}`,
	} {
		if s, err := load(raw); s != nil || !errors.Is(err, errData) {
			t.Errorf("accepted malformed record %s: %v", raw, err)
		}
	}
	s, err := load(`{"v":"x","values":{"user":""},"flash":{"notice":""}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"user", "notice"} {
		if v, ok := s.Get(key); !ok || v != "" {
			t.Errorf("empty field %q missing", key)
		}
	}
}

func TestLiveSessionLifecycle(t *testing.T) {
	if os.Getenv("M8_LIVE") != "1" {
		t.Skip("Redis required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:16379", MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	m, err := New(client, Options{Namespace: "m8_" + rand.Text(), TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	load := func(id string) *Session {
		s, e := m.Load(request(ctx, id))
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	write := func(f func(context.Context, http.ResponseWriter) error) *http.Cookie {
		w := httptest.NewRecorder()
		if e := f(ctx, w); e != nil {
			t.Fatal(e)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("expected one cookie")
		}
		return cookies[0]
	}
	stale := func(f func(context.Context, http.ResponseWriter) error) {
		w := httptest.NewRecorder()
		if e := f(ctx, w); !errors.Is(e, ErrConflict) || w.Header().Get("Set-Cookie") != "" {
			t.Fatal("stale write", e)
		}
	}
	s := load(newID())
	defer client.Del(ctx, m.key(s.ID()))
	s.Set("user", "42")
	s.Flash("notice", "订单")
	s.Now("only", "here")
	id := write(s.Save).Value
	if e := client.PExpire(ctx, m.key(id), 10*time.Second).Err(); e != nil {
		t.Fatal(e)
	}
	a, b := load(id), load(id)
	if ttl := client.PTTL(ctx, m.key(id)).Val(); ttl <= 0 || ttl > 10*time.Second {
		t.Fatal(ttl)
	}
	if v, _ := a.Get("notice"); v != "订单" {
		t.Fatal(v)
	}
	if _, ok := a.Get("only"); ok {
		t.Fatal("now leaked")
	}
	a.Set("winner", "first")
	b.Set("winner", "second")
	write(a.Save)
	stale(b.Save)
	if ttl := client.PTTL(ctx, m.key(id)).Val(); ttl < 40*time.Second {
		t.Fatal(ttl)
	}
	c, d := load(id), load(id)
	if _, ok := c.Get("notice"); ok {
		t.Fatal("flash survived")
	}
	if v, _ := c.Get("winner"); v != "first" {
		t.Fatal(v)
	}
	fresh := write(c.Rotate).Value
	defer client.Del(ctx, m.key(fresh))
	if fresh == id || load(id).ID() == id {
		t.Fatal("old ID active")
	}
	stale(d.Save)
	e, f := load(fresh), load(fresh)
	if v, _ := e.Get("user"); v != "42" {
		t.Fatal(v)
	}
	if cookie := write(e.Invalidate); cookie.MaxAge != -1 || cookie.Value != "" || load(fresh).ID() == fresh {
		t.Fatal("logout failed")
	}
	stale(f.Rotate)
	t.Log("flash aged over three requests; save refreshed expiry; concurrent snapshot rejected; rotation and invalidation blocked replay")
	short := load("")
	shortID := write(short.Save).Value
	defer client.Del(ctx, m.key(shortID))
	old := load(shortID)
	if err = client.PExpire(ctx, m.key(shortID), 50*time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	stale(old.Save)
	if load(shortID).ID() == shortID {
		t.Fatal("expired ID reused")
	}
	t.Log("expired cookie assigned fresh ID; stale save could not recreate expired session")
}

func TestBufferedCookies(t *testing.T) {
	ctx := t.Context()
	m, _ := New(stub{}, Options{Namespace: "test", TTL: time.Minute})
	for _, action := range []Action{Save, Rotate, Invalidate} {
		s, err := m.Load(request(ctx, ""))
		if err != nil {
			t.Fatal(err)
		}
		id := s.ID()
		resp := web.Text(200, "OK")
		resp.Headers.Add("Set-Cookie", "lang=zh")
		if s.Commit(ctx, &resp, Action(0)) == nil {
			t.Fatal("zero action accepted")
		}
		if err = s.Commit(ctx, &resp, action); err != nil {
			t.Fatal(err)
		}
		cookies := (&http.Response{Header: resp.Headers}).Cookies()
		if len(cookies) != 2 || cookies[0].Name != "lang" || cookies[1].Value != s.ID() {
			t.Fatal("cookie lost")
		}
		if action == Save && id != s.ID() || action == Rotate && id == s.ID() || action == Invalidate && s.ID() != "" {
			t.Fatal("wrong action")
		}
	}
}

// A raw record from the original HTTP session format must remain readable
// after a package move, including flash data and the Redis hash tag.
func TestExistingSessionRecord(t *testing.T) {
	const id = "0123456789012345678901234567890123456789"
	store := &recordReader{stub: stub{raw: `{"v":"prev","values":{"user":"42"},"flash":{"note":"已保存"}}`}}
	m, err := New(store, Options{Namespace: "shop", TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Load(request(t.Context(), id))
	if err != nil {
		t.Fatal(err)
	}
	if store.key != "hf:session:{shop}:"+id || s.ID() != id {
		t.Fatalf("wanted original key and ID, got %q and %q", store.key, s.ID())
	}
	for key, want := range map[string]string{"user": "42", "note": "已保存"} {
		if got, ok := s.Get(key); !ok || got != want {
			t.Errorf("%s: got %q (%t), want %q", key, got, ok, want)
		}
	}
}

type recordReader struct {
	stub
	key string
}

func (r *recordReader) Get(ctx context.Context, key string) *redis.StringCmd {
	r.key = key
	return r.stub.Get(ctx, key)
}
