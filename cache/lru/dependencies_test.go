package lru_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLocalStandardLibraryOnly(t *testing.T) {
	const pkg = "github.com/hyperf/hf/cache/lru"
	cmd := exec.CommandContext(t.Context(), "go", "list", "-mod=readonly", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", pkg)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list local cache dependencies: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != pkg {
		t.Fatalf("local cache must depend only on the standard library; got non-standard packages:\n%s", got)
	}
}
