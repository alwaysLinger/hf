//go:build linux || darwin

package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hf"
	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/sumdb/note"
)

// Use Go's real checksum client against an isolated signed test database.
// The record describes the original module, even when the proxy changes it.
func updateTestSumDB(t *testing.T, base, version string) {
	t.Helper()
	mod, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return os.Open(base + ".mod")
	})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := dirhash.HashZip(base+".zip", dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	key, verifier, err := note.GenerateKey(rand.Reader, "sum.hf.test")
	if err != nil {
		t.Fatal(err)
	}
	db := sumdb.NewTestServer(key, func(path, v string) ([]byte, error) {
		if path != hf.Framework || v != version {
			return nil, os.ErrNotExist
		}
		return fmt.Appendf(nil, "%s %s %s\n%s %s/go.mod %s\n", path, v, archive, path, v, mod), nil
	})
	server := httptest.NewServer(sumdb.NewServer(db))
	t.Cleanup(server.Close)
	t.Setenv("GOPATH", t.TempDir())
	t.Setenv("GOSUMDB", verifier+" "+server.URL)
	t.Setenv("GONOSUMDB", "none")
}

// The current tool and the working backup have different bytes and the
// same version. After each failure both must still work in their old places.
func testUpdateRecovery(t *testing.T, app, tool, backup, want string) {
	const target = "v1.4.0"
	const source = `package main
import ("fmt"; "os"; "path/filepath"; "runtime")
func main() {
	if filepath.Base(filepath.Dir(os.Args[0])) == "bin" { os.Exit(1) }
	fmt.Println("hf", "` + target + `", runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
}`
	proxy := t.TempDir()
	writeUpdateModule(t, proxy, hf.Framework, target, "cmd/hf/main.go", source)
	dir := filepath.Join(proxy, hf.Framework, "@v")
	writeTestFile(t, dir, "list", target+"\n")
	base := filepath.Join(dir, target)
	updateTestSumDB(t, base, target)
	bin := filepath.Dir(tool)
	before := discoverySnapshot(t, bin)
	current, prior := hfFileInfo(t, tool), hfFileInfo(t, backup)
	for _, failure := range []string{"interrupted download", "checksum mismatch", "installed self-check"} {
		t.Run(failure, func(t *testing.T) {
			t.Setenv("GOMODCACHE", filepath.Join(os.Getenv("GOMODCACHE"), t.Name()))
			code := source
			if failure == "checksum mismatch" {
				code += "\n// modified after signing\n"
			}
			writeUpdateModule(t, proxy, hf.Framework, target, "cmd/hf/main.go", code)
			var requested atomic.Bool
			files := http.FileServer(http.Dir(proxy))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/"+hf.Framework+"/@v/"+target+".zip" {
					requested.Store(true)
					if failure == "interrupted download" {
						w.Header().Set("Content-Length", "1000")
						w.Write([]byte("PK\x03\x04"))
						return
					}
				}
				files.ServeHTTP(w, r)
			}))
			defer server.Close()
			t.Setenv("GOPROXY", server.URL)
			cmd := exec.CommandContext(t.Context(), tool, "update", "--version", target)
			cmd.Dir = app
			out, err := cmd.CombinedOutput()
			msg := string(out)
			if err == nil || !requested.Load() || !strings.Contains(msg, "[2/5]") || strings.Contains(msg, server.URL) {
				t.Fatalf("expected update to fail after requesting the ZIP: %v\n%s", err, out)
			}
			if failure == "installed self-check" {
				if !strings.Contains(msg, "[5/5]") || !strings.Contains(msg, "hf version self-check failed") {
					t.Fatalf("expected failure after replacement: %s", out)
				}
			} else if strings.Contains(msg, "[3/5]") || !strings.Contains(msg, "go install failed") {
				t.Fatalf("expected Go to reject the download: %s", out)
			}
			if failure == "checksum mismatch" {
				// hf suppresses the raw Go diagnostic. Confirm the reason independently.
				t.Setenv("GOWORK", "off")
				runCmdFail(t, t.TempDir(), "go", "checksum mismatch", "mod", "download", hf.Framework+"@"+target)
			}
			if !os.SameFile(current, hfFileInfo(t, tool)) || !os.SameFile(prior, hfFileInfo(t, backup)) ||
				!maps.Equal(before, discoverySnapshot(t, bin)) {
				t.Fatal("failed update changed the installation")
			}
			for _, file := range []string{tool, backup} {
				if got := runCmd(t, app, file, "version"); got != want {
					t.Fatalf("%s version: %q, want %q", file, got, want)
				}
			}
		})
	}
}
