package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/huangdijia/hyperf-go/src"
)

func TestRPCScaffold(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := filepath.Join(t.TempDir(), "catalog")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		must(err)
		return data
	}
	must(bundle.Create(root, "example.org/catalog"))
	must(run([]string{"generate", root}))
	manifest := filepath.Join(root, "wired", "manifest.json")
	assembly := filepath.Join(root, "wired", "zz_hyperf.gen.go")
	before, code := read(manifest), read(assembly)
	modules := filepath.Join(root, "modules")
	shared := filepath.Join(modules, "hfrpc")
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected path %s: %v", path, err)
		}
	}
	fail := func(want string) {
		t.Helper()
		err := run([]string{"make", "rpc", "billing", root})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
		absent(filepath.Join(modules, "rpc_billing"))
		if !bytes.Equal(before, read(manifest)) || !bytes.Equal(code, read(assembly)) {
			t.Fatal("changed previous assembly")
		}
	}

	must(os.Mkdir(shared, 0755))
	marker := filepath.Join(shared, "entry.go")
	must(os.WriteFile(marker, []byte("package hfrpc\n"), 0644))
	fail("hfrpc")
	if string(read(marker)) != "package hfrpc\n" {
		t.Fatal("overwrote user file")
	}

	user := filepath.Join(modules, "custom")
	must(os.Rename(shared, user))
	entry := filepath.Join(user, "entry.go")
	must(os.WriteFile(entry, []byte(`package custom
import (
	"net/http"
	"github.com/huangdijia/hyperf-go/src/web"
)
//hyperf:route POST /rpc
func Existing(*http.Request)(web.Response,error){return web.Text(200,""),nil}
`), 0644))
	fail("duplicate route POST /rpc")
	absent(shared)

	// A custom server provider wins even under a user-defined module name.
	must(os.WriteFile(entry, []byte(`package custom
import (
	"time"
	"github.com/huangdijia/hyperf-go/src/rpc"
)
//hyperf:provide
func Custom() (*rpc.Server,error) { return rpc.NewServer(time.Second,nil) }
`), 0644))
	for _, name := range []string{"billing", "orders"} {
		must(run([]string{"make", "rpc", name, root}))
		absent(shared)
	}
	must(run([]string{"check", root}))
	for _, symbol := range []string{"custom.Custom", "rpc_billing.Register", "rpc_orders.Register"} {
		if !bytes.Contains(read(manifest), []byte(symbol)) {
			t.Fatalf("missing %s", symbol)
		}
	}
}
