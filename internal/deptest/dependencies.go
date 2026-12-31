// Package deptest checks production imports without counting a package's tests.
package deptest

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Check rejects exact import paths or package trees ending in "/...".
// Without a list, only the standard library is allowed.
func Check(t *testing.T, root string, forbidden ...string) {
	t.Helper()
	const format = "{{if not .Standard}}{{.ImportPath}} {{join .Imports \" \"}}{{end}}"
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-mod=readonly", "-f", format, root)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GONOPROXY=none")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list dependencies of %s: %v: %s", root, err, out)
	}
	imports := make(map[string][]string)
	for line := range strings.Lines(string(out)) {
		if fields := strings.Fields(line); len(fields) > 0 {
			imports[fields[0]] = fields[1:]
		}
	}
	if _, ok := imports[root]; !ok {
		t.Fatalf("go list did not return %s", root)
	}

	// Keep the first (shortest) path to each non-standard package.
	seen := map[string]bool{root: true}
	paths := [][]string{{root}}
	for len(paths) > 0 {
		path := paths[0]
		paths = paths[1:]
		for _, dep := range imports[path[len(path)-1]] {
			if _, ok := imports[dep]; !ok || seen[dep] {
				continue
			}
			seen[dep] = true
			next := append(slices.Clip(path), dep)
			if len(forbidden) == 0 || slices.ContainsFunc(forbidden, func(p string) bool {
				root, tree := strings.CutSuffix(p, "/...")
				return dep == root || tree && strings.HasPrefix(dep, root+"/")
			}) {
				t.Errorf("forbidden dependency: %s", strings.Join(next, " -> "))
				continue
			}
			paths = append(paths, next)
		}
	}
}
