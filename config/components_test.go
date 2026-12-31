package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComponentOverrides(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "components"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("app.json", `{"services":{"mail":{"timeout":2,"port":80}}}`)
	write("components/services.mail.json", `{"timeout":3,"port":81,"limit":4}`)
	write("components/inactive.json", "not a profile")
	write("local.json", `{"services":{"mail":{"port":82,"limit":5}}}`)
	lookup := func(k string) (string, bool) { return "6", k == "HF_CFG__SERVICES__MAIL__LIMIT" }
	load := func() (map[string]any, error) {
		return LoadProfileWithComponents(nil, dir, "local", lookup, "services.mail")
	}
	v, err := load()
	if err != nil {
		t.Fatal(err)
	}
	repo := New(v)
	if repo.Get("services.mail.timeout", nil) != 3 || repo.Get("services.mail.port", nil) != 82 ||
		repo.Get("services.mail.limit", nil) != 6 || repo.Has("inactive") {
		t.Fatal("incorrect overlay order")
	}
	legacy, err := LoadProfile(nil, dir, "local", nil)
	if err != nil || New(legacy).Get("services.mail.timeout", nil) != 2 {
		t.Fatal("legacy loader read component files", err)
	}
	write("components/services.mail.json", `{"limit":7,"limit":"private-value"}`)
	if v, err = load(); err == nil || v != nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("duplicate keys accepted or leaked")
	}
	if err := os.Remove(filepath.Join(dir, "components/services.mail.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = load(); err != nil {
		t.Fatal("optional file", err)
	}
	if err := os.Symlink("../app.json", filepath.Join(dir, "components/services.mail.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = load(); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestComponentMounts(t *testing.T) {
	for _, bad := range [][]string{
		{""}, {"../other"}, {"hf_deployment.keys"}, {"http.addr"}, {"a", "a.b"},
		{"a.b", "a"}, {"a", "a"}, {"bad/key"}, {"bad..key"}, {strings.Repeat("a", 181)},
	} {
		if CheckMounts(bad...) == nil {
			t.Fatal(bad)
		}
	}
	if err := CheckMounts("order.api", "order.events", "orders"); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"[]", "null", `{"a":true} {}`, `{"a":null,"a":1}`, strings.Repeat(" ", 1<<20) + "{}"} {
		if _, err := ParseProfile([]byte(input)); err == nil {
			t.Fatal("invalid template accepted")
		}
	}
}

func TestComponentMountPolicy(t *testing.T) {
	deep := strings.Repeat("a.", 31) + "leaf_1"
	if err := CheckMounts(deep, strings.Repeat("x", 180), "listeners.job", "commands", "aspects", "annotations", "publish", "app.dependencies"); err != nil {
		t.Fatal(err)
	}
	// Size and depth precede reserved roots, then segment syntax. Overlaps
	// are checked only after all individual mounts pass.
	const (
		invalid  = "config: invalid or duplicate component mount"
		reserved = "config: reserved component mount"
		syntax   = "config: invalid component path"
		overlap  = "config: overlapping component mounts"
	)
	for _, tc := range []struct {
		mounts []string
		want   string
	}{
		{[]string{"http." + deep}, invalid},
		{[]string{"http." + strings.Repeat("x", 176)}, invalid},
		{[]string{"http..bad"}, reserved},
		{[]string{"shutdown"}, reserved},
		{[]string{"hf_deployment.files"}, reserved},
		{[]string{"dependencies.cache"}, reserved},
		{[]string{"app.name", "app.name"}, invalid},
		{[]string{"app", "app.mail.host"}, overlap},
		{[]string{"app.mail.host", "app"}, overlap},
		{[]string{"app.mail", "app", "bad__key"}, syntax},
		{[]string{"app..mail"}, syntax},
	} {
		if err := CheckMounts(tc.mounts...); err == nil || err.Error() != tc.want {
			t.Errorf("CheckMounts(%q) = %v, want %s", tc.mounts, err, tc.want)
		}
	}
}
