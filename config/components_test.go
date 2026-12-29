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
