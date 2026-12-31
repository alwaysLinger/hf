package hf

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestWebDependencies(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-mod=readonly", "./web")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list web dependencies: %v: %s", err, out)
	}
	for _, dep := range strings.Fields(string(out)) {
		switch dep {
		case Framework + "/web/session", "github.com/redis/go-redis/v9":
			t.Errorf("web imports %s", dep)
		}
	}
}
