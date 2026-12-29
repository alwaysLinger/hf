package filesystem

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const key = "orders/1.txt"

func roundtrip(t *testing.T, s Storage) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	input := strings.Repeat("order ", 32768)
	if err := s.Put(ctx, key, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	r, err := s.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || r.Close() != nil || string(got) != input {
		t.Fatal("stream mismatch")
	}
	if err := s.Remove(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("expected missing object", err)
	}
}

type fail struct{}

func (fail) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func TestLocal(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	roundtrip(t, l)
	ctx := t.Context()
	if err = l.Put(ctx, key, strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	if err = l.Put(ctx, key, io.MultiReader(strings.NewReader("partial"), fail{})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	file := filepath.Join(dir, key)
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("expected private file", err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "old" {
		t.Fatal("failed upload replaced file")
	}
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil || len(entries) != 1 {
		t.Fatal("orphan temporary file")
	}
	if err = os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err = l.Put(ctx, "link/file", strings.NewReader("oops")); err == nil {
		t.Fatal("followed escaping symlink")
	}
	for _, k := range []string{"", ".", "/abs", "a//b", "a/../b", `..\a`, "c:etc"} {
		if err = l.Put(ctx, k, strings.NewReader("x")); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(k, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err = l.Put(canceled, key, strings.NewReader("x")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSignedURLPolicy(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/target", 307) }))
	calls := 0
	o, err := NewObjects(func(_ context.Context, m, k string, ttl time.Duration) (string, error) {
		calls++
		if k != key || m != "GET" || ttl != time.Minute*5 {
			t.Fatal("wrong signing scope")
		}
		return s.URL + "/" + k + "?token=private", nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = o.Open(t.Context(), "../private"); err == nil || calls != 0 {
		t.Fatal("signed invalid path")
	}
	if _, err = o.SignedURL(t.Context(), key, 0); err == nil || calls != 0 {
		t.Fatal("signed invalid lifetime")
	}
	if _, err = o.Open(t.Context(), key); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatal("redirect followed")
	}
	s.Close()
	if _, err = o.Open(t.Context(), key); err == nil || strings.Contains(err.Error(), "token") {
		t.Fatal("transport failure leaked URL")
	}
}

func TestLiveS3(t *testing.T) {
	raw := os.Getenv("M6_OBJECT_URLS")
	if raw == "" {
		t.Skip("requires isolated .github/checks/data/storage.py")
	}
	var urls map[string]string
	if json.Unmarshal([]byte(raw), &urls) != nil {
		t.Fatal("invalid URL fixture")
	}
	o, err := NewObjects(func(_ context.Context, method, k string, ttl time.Duration) (string, error) {
		if k != key || ttl != 5*time.Minute || !strings.HasPrefix(urls[method], "http://127.0.0.1:19176/") {
			t.Fatal("unexpected signing scope")
		}
		return urls[method], nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	roundtrip(t, o)
	urls["GET"] = strings.Replace(urls["GET"], "X-Amz-Signature=", "X-Amz-Signature=bad", 1)
	if _, err := o.Open(t.Context(), key); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatal("expected invalid signature rejection", err)
	}
	t.Log("presigned S3 PUT, GET 196608 bytes, DELETE, GET 404, malformed signature 400")
}
