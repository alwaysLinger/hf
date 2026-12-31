package hf

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWebDependencies(t *testing.T) {
	checkDependencies(t, "web", Framework+"/web/session", "github.com/redis/go-redis/v9")
}

func TestORMDependencies(t *testing.T) {
	checkDependencies(t, "orm", Framework+"/modelcache", "github.com/redis/go-redis/v9")
}

func TestModelCacheDependencies(t *testing.T) {
	checkDependencies(t, "modelcache", Framework+"/orm")
}

func checkDependencies(t *testing.T, pkg string, forbidden ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-mod=readonly", "./"+pkg)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list %s dependencies: %v: %s", pkg, err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if slices.Contains(forbidden, dep) {
			t.Errorf("%s imports %s", pkg, dep)
		}
	}
}
