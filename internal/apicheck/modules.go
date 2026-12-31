package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/mod/modfile"
)

// Pin the SHA-256 of each historical go.mod's module path (without a
// trailing newline). This lets current checkouts reject mixed imports even
// in a source archive with no Git history. Only an archived root needs the
// original declaration, which must agree with its pinned identity.
type moduleHistory struct {
	revisions map[string]string
	readMod   func(revision string) ([]byte, error)
}

func frameworkHistory() moduleHistory {
	return moduleHistory{
		revisions: map[string]string{
			"096e44943523d9cf506e106587abaef076abfb69a3c633e4282a1290e601c8b2": "efcb55459843127e91ae14bc718197ef44e61239",
			"90fd5f338b502ff65779537f516846dbb8ad0e7d64c9d6f1c93870255cddf3dc": "427945e166552b2499e9e1eb25f88aced9f6989b",
		},
		readMod: func(revision string) ([]byte, error) {
			cmd := exec.Command("git", "--no-replace-objects", "cat-file", "blob", revision+":go.mod")
			// Also deny transports on Git versions without GIT_NO_LAZY_FETCH.
			cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
			return cmd.Output()
		},
	}
}

// All framework identities have the form host/owner/repository. Check
// each distinct repository once, not each of its exported packages.
func repository(pkg string) string {
	slashes := 0
	for i, c := range pkg {
		if c == '/' {
			slashes++
			if slashes == 3 {
				return pkg[:i]
			}
		}
	}
	if slashes == 2 {
		return pkg
	}
	return ""
}

func moduleDigest(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}

func (h moduleHistory) known(path string) bool {
	return path == module || h.revisions[moduleDigest(path)] != ""
}

func (h moduleHistory) verify(path string) error {
	if path == module {
		return nil
	}
	rev := h.revisions[moduleDigest(path)]
	if rev == "" {
		return fmt.Errorf("unexpected framework module %q", path)
	}
	data, err := h.readMod(rev)
	if err != nil {
		return fmt.Errorf("read %s:go.mod from local framework history (full checkout required): %w", rev, err)
	}
	if modfile.ModulePath(data) != path {
		return fmt.Errorf("framework module does not match %s:go.mod", rev)
	}
	return nil
}
