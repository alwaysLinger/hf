package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/src/internal/skills"
)

func testSeed(t *testing.T) (ed25519.PublicKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, base64.StdEncoding.EncodeToString(priv.Seed())
}

func TestPack(t *testing.T) {
	pub, seed := testSeed(t)
	dir := filepath.Join(t.TempDir(), "new")
	expiry := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	args := []string{"--out", dir, "--sequence", "5", "--expires", expiry, "--notes", "Local verification"}
	var stdout bytes.Buffer
	if err := run(args, strings.NewReader(seed+"\r\n"), &stdout); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), seed) {
		t.Fatal("seed printed")
	}
	b, err := skills.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	names, err := os.ReadDir(dir)
	if err != nil || len(names) != 4 {
		t.Fatal("wrong output inventory", err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || bytes.Contains(data, []byte(seed)) {
			t.Fatal("missing or unsafe output", name, err)
		}
		return data
	}
	if got := strings.TrimSpace(string(read("public-key.txt"))); got != base64.StdEncoding.EncodeToString(pub) {
		t.Fatal("public key mismatch")
	}
	base := "hf-skills-" + b.Version
	idx, zip := read("index.json"), read(base+".zip")
	expected, err := skills.Offline(idx, b.Version, zip)
	if err != nil || !bytes.Equal(expected, read(base+".hfskills")) {
		t.Fatal("standalone package differs from published files", err)
	}
	src := skills.Source{Key: pub}
	got, selected, err := src.Read(filepath.Join(dir, base+".hfskills"), b.Version, skills.Floor{})
	if err != nil || selected.Sequence != 5 || selected.Notes != "Local verification" || skills.Digest(got) != skills.Digest(b) {
		t.Fatal("signed archive does not match the catalog", err)
	}
	expires, err := time.Parse(time.RFC3339, expiry)
	if err != nil {
		t.Fatal(err)
	}
	src.Now = func() time.Time { return expires }
	if _, _, err := src.Open(expected, "", skills.Floor{}); err == nil {
		t.Fatal("wrong expiry")
	}
	_, second := testSeed(t)
	if err := run(args, strings.NewReader(second), io.Discard); err == nil || !bytes.Equal(idx, read("index.json")) {
		t.Fatal("replaced existing output")
	}
}

func TestPackRefusesInvalidInput(t *testing.T) {
	_, seed := testSeed(t)
	dir := filepath.Join(t.TempDir(), "absent")
	expiry := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	args := []string{"--out", dir, "--sequence", "1", "--expires", expiry}
	check := func(argv []string, data string) {
		t.Helper()
		var out bytes.Buffer
		err := run(argv, strings.NewReader(data), &out)
		if err == nil || strings.Contains(err.Error()+out.String(), seed) {
			t.Fatal("accepted invalid input or leaked key material")
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatal("created output directory")
		}
	}
	for _, invalid := range []string{"", "non-base64", seed[:40], seed + "\n" + seed, seed + strings.Repeat(" ", 1024)} {
		check(args, invalid)
	}
	for _, argv := range [][]string{
		args[2:], args[:4], {"--out", dir, "--expires", expiry},
		{"--out", dir, "--sequence", "0", "--expires", expiry},
		{"--out", dir, "--sequence", "2", "--expires", "2020-01-01T00:00:00Z"},
		{"--out", dir, "--sequence", "2", "--expires", "tomorrow"},
		{"--out", dir, "--sequence", seed, "--expires", expiry},
		append(args, "--key", seed), append(args, seed), append(args, "--notes", "line1\nline2"),
	} {
		check(argv, seed)
	}
	var out bytes.Buffer
	if err := run([]string{"--help"}, nil, &out); err != nil || !strings.Contains(out.String(), "stdin") {
		t.Fatal("missing offline signing help", err)
	}
}

func TestPackRefusesExistingPaths(t *testing.T) {
	_, seed := testSeed(t)
	root := t.TempDir()
	original := filepath.Join(root, "original")
	if err := os.WriteFile(original, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	targets := []string{root, original, filepath.Join(root, "missing", "child")}
	if err := os.Symlink(root, link); err == nil {
		targets = append(targets, link)
	}
	for _, dir := range targets {
		args := []string{"--out", dir, "--sequence", "1", "--expires", time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
		if err := run(args, strings.NewReader(seed), io.Discard); err == nil {
			t.Fatal("accepted non-fresh output")
		}
	}
	if body, err := os.ReadFile(original); err != nil || string(body) != "keep" {
		t.Fatal("existing file changed")
	}
	if _, err := os.Stat(filepath.Join(root, "index.json")); !os.IsNotExist(err) {
		t.Fatal("wrote index to existing directory")
	}
}

func TestPackCleansPartialOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new")
	// The second exclusive create fails after a successful write.
	if err := writeNew(path, []asset{{"part", []byte("one")}, {"part", []byte("two")}}); err == nil {
		t.Fatal("overwrote prior output")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("left incomplete package")
	}
}
