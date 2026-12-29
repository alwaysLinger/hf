// Package skills manages HF's Markdown skills independently of an HF application.
package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

const (
	MaxFile  = 256 << 10
	MaxBytes = 4 << 20
	MaxFiles = 512
)

type Bundle struct {
	Version string
	Files   map[string][]byte
}

type Manifest struct {
	Version string            `json:"version"`
	Digest  string            `json:"digest"`
	Pinned  bool              `json:"pinned"`
	Files   map[string]string `json:"files"`
}

type Change struct {
	Path   string `json:"path"`
	Action string `json:"action"`
}

type State struct {
	Installed *Manifest `json:"installed,omitempty"`
	Changes   []Change  `json:"changes"`
	Conflicts []string  `json:"conflicts"`
	Previous  string    `json:"previous,omitempty"`
}

func ValidVersion(version string) bool {
	v := "v" + version
	return len(version) <= 64 && semver.Canonical(v) == v && semver.Prerelease(v) == ""
}

var slug = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")

func ValidPath(name string) bool {
	skill, rest, ok := strings.Cut(name, "/")
	if !ok || len(skill) > 64 || !strings.HasPrefix(skill, "hf-") || !slug.MatchString(skill) {
		return false
	}
	if rest == "SKILL.md" {
		return true
	}
	ref, ok := strings.CutPrefix(rest, "references/")
	if !ok || len(ref) > 96 || !strings.HasSuffix(ref, ".md") || !slug.MatchString(strings.TrimSuffix(ref, ".md")) || !filepath.IsLocal(ref) {
		return false
	}
	// Always reject reserved device names, even on the machine building the archive.
	base := strings.TrimSuffix(ref, ".md")
	switch base {
	case "aux", "con", "nul", "prn":
		return false
	}
	return !(len(base) == 4 && (strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt")) && base[3] >= '0' && base[3] <= '9')
}

func Names[T any](files map[string]T) []string {
	names := []string{}
	for path := range files {
		if name, ok := strings.CutSuffix(path, "/SKILL.md"); ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func ValidateBundle(b Bundle) error {
	if !ValidVersion(b.Version) || len(b.Files) == 0 || len(b.Files) > MaxFiles {
		return fmt.Errorf("invalid skills version or file count")
	}
	total := 0
	for name, body := range b.Files {
		total += len(body)
		if !ValidPath(name) || len(body) == 0 || len(body) > MaxFile || total > MaxBytes || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			return fmt.Errorf("invalid skill path, size or text: %.160q", name)
		}
		skill, _, _ := strings.Cut(name, "/")
		if _, ok := b.Files[skill+"/SKILL.md"]; !ok {
			return fmt.Errorf("missing SKILL.md for %s", skill)
		}
		if name != skill+"/SKILL.md" {
			continue
		}
		text := strings.ReplaceAll(string(body), "\r\n", "\n")
		head, content, ok := strings.Cut(text, "\n---\n")
		prefix := "---\nname: " + skill + "\ndescription: "
		description, match := strings.CutPrefix(head, prefix)
		if !ok || !match || strings.TrimSpace(content) == "" || strings.TrimSpace(description) == "" || strings.Contains(description, "\n") || utf8.RuneCountInString(description) > 1024 {
			return fmt.Errorf("invalid skill name, description or instructions: %s", name)
		}
	}
	return nil
}

func ManifestDigest(version string, files map[string]string) string {
	// encoding/json orders string keys, so the identity is independent of file order.
	data, _ := json.Marshal(struct {
		Version string            `json:"version"`
		Files   map[string]string `json:"files"`
	}{version, files})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func Digest(b Bundle) string {
	hashes := make(map[string]string, len(b.Files))
	for file, data := range b.Files {
		hashes[file] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return ManifestDigest(b.Version, hashes)
}
