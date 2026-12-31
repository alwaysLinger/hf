package hf

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestWebDependencies(t *testing.T) {
	checkDependencies(t, "web", "web/session")
}

func TestORMDependencies(t *testing.T) {
	checkDependencies(t, "orm", "orm/modelcache")
}

func checkDependencies(t *testing.T, pkg, optional string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-mod=readonly", "./"+pkg)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list %s dependencies: %v: %s", pkg, err, out)
	}
	for _, dep := range strings.Fields(string(out)) {
		switch dep {
		case Framework + "/" + optional, "github.com/redis/go-redis/v9":
			t.Errorf("%s imports %s", pkg, dep)
		}
	}
}
