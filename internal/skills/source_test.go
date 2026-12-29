package skills

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sourceFixture(t *testing.T) (Source, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return Source{Key: pub, Now: func() time.Time { return time.Unix(1800000000, 0) }}, key
}

func sourceBundle(version string) Bundle {
	return Bundle{Version: version, Files: map[string][]byte{
		"hf-demo/SKILL.md":             []byte("---\nname: hf-demo\ndescription: demo\n---\n\n# Demo " + version + "\n"),
		"hf-demo/references/checks.md": []byte("Use the project tests.\n"),
	}}
}

func sourceRelease(version string, data []byte) Release {
	return Release{Version: version, MinProtocol: 1, MaxProtocol: 1, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func sourceIndex(s Source, releases ...Release) Index {
	return Index{Format: IndexFormat, Sequence: 10, Expires: s.Now().UTC().Add(time.Hour), Releases: releases}
}

func signedForTest(t *testing.T, key ed25519.PrivateKey, index Index) []byte {
	t.Helper()
	raw, err := SignIndex(index, key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSourceOnlineAndOffline(t *testing.T) {
	s, key := sourceFixture(t)
	archives := map[string][]byte{}
	var releases []Release
	for _, v := range []string{"1.10.0", "1.9.0", "2.0.0"} {
		raw, err := BuildArchive(sourceBundle(v))
		if err != nil {
			t.Fatal(err)
		}
		archives["/stable/hf-skills-"+v+".zip"] = raw
		releases = append(releases, sourceRelease(v, raw))
	}
	releases[2].MinProtocol, releases[2].MaxProtocol = 2, 3
	releases = append(releases, sourceRelease("3.0.0-beta.1", []byte("preview")))
	signed := signedForTest(t, key, sourceIndex(s, releases...))
	var downloads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer local-auth" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request")
			w.WriteHeader(400)
			return
		}
		switch {
		case r.URL.Path == "/stable/index.json":
			w.Write(signed)
		case archives[r.URL.Path] != nil:
			downloads.Add(1)
			w.Write(archives[r.URL.Path])
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	s.URL, s.Client, s.Token = server.URL+"/stable/index.json", server.Client(), "local-auth"
	latest, err := s.Check(t.Context(), "", Floor{})
	if err != nil || latest.Version != "1.10.0" || latest.Sequence != 10 || len(latest.Hash) != 64 || downloads.Load() != 0 {
		t.Fatalf("latest: %+v %v", latest.Release, err)
	}
	pinned, err := s.Check(t.Context(), "1.9.0", latest.Floor)
	if err != nil || pinned.Version != "1.9.0" {
		t.Fatal(pinned.Version, err)
	}
	for _, v := range []string{"2.0.0", "1.8.0", "../../bad", "v1.9.0", "1.10.0-rc.1"} {
		if _, err := s.Check(t.Context(), v, latest.Floor); err == nil {
			t.Fatalf("selected %s", v)
		}
	}
	edited := latest
	edited.Size++
	if _, _, err := s.Fetch(t.Context(), edited); err == nil || downloads.Load() != 0 {
		t.Fatal("unverified selection downloaded")
	}
	bundle, data, err := s.Fetch(t.Context(), pinned)
	if err != nil || downloads.Load() != 1 || Digest(bundle) != Digest(sourceBundle("1.9.0")) {
		t.Fatal("download", err)
	}
	server.Close()
	offline := Source{Key: s.Key, Now: s.Now}
	path := filepath.Join(t.TempDir(), "cache.hfskills")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, sel, err := offline.Read(path, "", latest.Floor)
	if err != nil || sel.Floor != pinned.Floor || sel.Version != "1.9.0" || Digest(got) != Digest(bundle) {
		t.Fatal("offline replay", err)
	}
	if _, _, err := offline.Open(data, "1.10.0", Floor{}); err == nil {
		t.Fatal("wrong offline version accepted")
	}
	if _, _, err := offline.Read(filepath.Dir(path), "", Floor{}); err == nil {
		t.Fatal("directory accepted")
	}
	link := path + ".link"
	if err := os.Symlink(path, link); err == nil {
		if _, _, err := offline.Read(link, "", Floor{}); err == nil {
			t.Fatal("symlink accepted")
		}
	}

	t.Run("hard-linked cache and offline package", func(t *testing.T) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveCache(dir, pinned, data); err != nil {
			t.Fatal(err)
		}
		floor, cached, err := LatestCache(dir, pinned.Version)
		if err != nil || cached == "" {
			t.Fatal("missing cache entry", err)
		}
		copyPath := filepath.Join(dir, "linked.hfskills")
		if err := os.Link(cached, copyPath); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{copyPath, cached} {
			if _, _, err := offline.Read(name, pinned.Version, floor); err == nil {
				t.Error("accepted hard-linked archive", name)
			}
		}
		if err := os.Remove(copyPath); err != nil {
			t.Fatal(err)
		}
		if _, _, err := offline.Read(cached, pinned.Version, floor); err != nil {
			t.Fatal("refused restored single-link cache entry", err)
		}
	})
}

func TestSourceRejectsReplayAndTampering(t *testing.T) {
	s, key := sourceFixture(t)
	raw, err := BuildArchive(sourceBundle("1.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	good := sourceIndex(s, sourceRelease("1.0.0", raw))
	signed := signedForTest(t, key, good)
	wrap := func(index, zip []byte) []byte {
		t.Helper()
		data, err := Offline(index, "1.0.0", zip)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := wrap(signed, raw)
	_, verified, err := s.Open(data, "", Floor{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, src Source, data []byte, floor Floor) {
		t.Helper()
		if _, _, err := src.Open(data, "", floor); err == nil {
			t.Errorf("accepted %s", what)
		}
	}
	other, _ := sourceFixture(t)
	check("wrong key", other, data, Floor{})
	check("missing key", Source{}, data, Floor{})
	check("lower sequence", s, data, Floor{Sequence: 11, Hash: verified.Hash})
	forked := good
	forked.Expires = forked.Expires.Add(time.Minute)
	check("same-sequence fork", s, wrap(signedForTest(t, key, forked), raw), verified.Floor)
	forked.Sequence++
	if _, next, err := s.Open(wrap(signedForTest(t, key, forked), raw), "", verified.Floor); err != nil || next.Sequence != forked.Sequence || next.Hash == verified.Hash {
		t.Fatal("failed to accept renewed index", err)
	}
	later := s
	later.Now = func() time.Time { return good.Expires }
	check("expired", later, data, Floor{})
	corrupt := bytes.Clone(raw)
	corrupt[len(raw)/2] ^= 1
	check("bad archive hash", s, wrap(signed, corrupt), Floor{})
	check("truncated archive", s, wrap(signed, raw[:len(raw)-1]), Floor{})
	check("trailing JSON", s, append(data, '{', '}'), Floor{})
	check("oversized offline data", s, make([]byte, MaxOffline+1), Floor{})
	var envelope map[string][]byte
	if err := json.Unmarshal(signed, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope["payload"] = bytes.ReplaceAll(envelope["payload"], []byte("1.0.0"), []byte("9.0.0"))
	tampered, _ := json.Marshal(envelope)
	check("unsigned index edit", s, wrap(tampered, raw), Floor{})
	// A valid signature does not authorize a different format or ambiguous fields.
	payload, _ := json.Marshal(good)
	for _, bad := range [][]byte{
		bytes.ReplaceAll(payload, []byte(IndexFormat), []byte("other/v1")),
		bytes.ReplaceAll(payload, []byte(`"sequence":10`), []byte(`"sequence":11,"sequence":10`)),
		bytes.ReplaceAll(payload, []byte(`"sequence":10`), []byte(`"sequence":0`)),
		bytes.ReplaceAll(payload, []byte(`"sequence":10`), []byte(`"url":"https://other.example/","sequence":10`)),
	} {
		envelope["payload"], envelope["signature"] = bad, ed25519.Sign(key, bad)
		signedBad, _ := json.Marshal(envelope)
		check("malformed signed index", s, wrap(signedBad, raw), Floor{})
	}
	if _, err := SignIndex(sourceIndex(s, good.Releases[0], good.Releases[0]), key); err == nil {
		t.Fatal("duplicate version")
	}
	if _, err := SignIndex(good, nil); err == nil {
		t.Fatal("missing signing key")
	}
}

func TestSourceTransportBoundaries(t *testing.T) {
	s, key := sourceFixture(t)
	const private = "private-test-value"
	s.Token = private
	leaked := atomic.Bool{}
	foreign := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer foreign.Close()
	signed := signedForTest(t, key, sourceIndex(s, sourceRelease("1.0.0", []byte("abc"))))
	releaseWait := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, foreign.URL+"/?key="+private, http.StatusFound)
		case "/index.json":
			w.Write(signed)
		case "/hf-skills-1.0.0.zip":
			http.Redirect(w, r, foreign.URL+"/?access="+private, http.StatusTemporaryRedirect)
		case "/declared":
			w.Header().Set("Content-Length", "1048576")
		case "/large":
			w.(http.Flusher).Flush()
			w.Write(make([]byte, 1<<20))
		case "/wait":
			// Returning on request cancellation can send an empty 200 while
			// the client is timing out. Wait for Check to finish instead.
			select {
			case <-releaseWait:
			case <-time.After(time.Second): // Fail if the short client timeout is ignored.
			}
		default:
			http.Error(w, private, http.StatusNotFound)
		}
	}))
	defer server.Close()
	defer close(releaseWait)
	s.Client = server.Client()
	safe := func(err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), private) || strings.Contains(err.Error(), server.URL) {
			t.Fatalf("unsafe error: %v", err)
		}
	}
	for _, address := range []string{
		"http://127.0.0.1/index.json", "https://user:" + private + "@invalid.example/index.json",
		server.URL + "/index.json?key=" + private, server.URL + "/#" + private,
		server.URL + "/redirect", server.URL + "/missing",
	} {
		s.URL = address
		_, err := s.Check(t.Context(), "", Floor{})
		safe(err)
	}
	for _, route := range []string{"/large", "/declared"} {
		s.URL = server.URL + route
		_, err := s.Check(t.Context(), "", Floor{})
		safe(err)
		if !strings.Contains(err.Error(), "size limit") {
			t.Fatal("response size limit not enforced", err)
		}
	}
	s.URL = server.URL + "/index.json"
	sel, err := s.Check(t.Context(), "", Floor{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Fetch(t.Context(), sel)
	safe(err)
	if leaked.Load() {
		t.Fatal("followed redirect")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Check(ctx, "", Floor{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	s.URL = server.URL + "/wait"
	s.Client.Timeout = 30 * time.Millisecond
	if _, err := s.Check(t.Context(), "", Floor{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}
