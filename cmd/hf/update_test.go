package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/hyperf/hf"
)

const mainBuild = "v0.0.0-20261228063122-c4198228852f"

func TestUpdateHelp(t *testing.T) {
	var help strings.Builder
	if err := writeHelp(&help, []string{"update"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hf update --check --version VERSION", "hf update --version VERSION",
		"pseudo-version", ".hf.previous", hfPackage} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("missing %q in update help", want)
		}
	}
}

func TestUpdateOptions(t *testing.T) {
	for _, args := range [][]string{
		{"--direct", "--rollback"}, {"--direct=false"}, {"--direct", "--json"},
		{"--force", "--check"}, {"--force", "--rollback"}, {"--force=false"}, {"--force", "--json"},
		{"-f", "--check"}, {"--rollback", "-f"}, {"-f=false"}, {"-f", "--json"},
		{"--json"}, {"--check", "--rollback"}, {"--rollback", "--channel", "stable"},
		{"--version", "v1.0.0", "--channel", "main"}, {"--channel", "beta"}, {"--channel="},
		{"--check", "foo"}, {"--version", "main"}, {"--version", "c4198228852f"}, {"--version", "v1.2"},
		{"--version", "v2.1.0"}, {"--version", "v1.0.0+incompatible"}, {"--version", "example.org/hf@v1.0.0"},
		{"--version", "v1.0.0", "--version", "v1.1.0"}, {"--check=false"}, {"--rollback=false"},
	} {
		if _, err := parseUpdate(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, args := range [][]string{nil, {"--check", "--json"}, {"--rollback"}, {"--version", mainBuild},
		{"--force"}, {"--channel", "main", "--force"}, {"--version", mainBuild, "--force"},
		{"--version=v1.2.0-beta.1"}, {"--channel=stable"}, {"--check", "--channel", "main"}} {
		if _, err := parseUpdate(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestUpdateDirect(t *testing.T) {
	for _, args := range [][]string{nil, {"--check", "--json"}, {"--channel", "main"}, {"-f", "--channel=stable"}, {"--version", mainBuild}} {
		opts, err := parseUpdate(append(args, "--direct"))
		if err != nil || !opts.direct {
			t.Errorf("--direct with %v: %+v, %v", args, opts, err)
		}
	}
	for _, tc := range []struct {
		proxy, bypass string
		hint          bool
	}{
		{"https://example.org,direct", "", true},
		{"file:///tmp/proxy|off", "none", true},
		{" , https://example.org |direct", "example.org,github.com/hyperf/*", false},
		{"https://example.org", hf.Framework, false},
		{"direct", "", false},
		{" off |https://example.org", "none", false},
		{"", "", false},
	} {
		p := updateProxy{GOPROXY: tc.proxy, GONOPROXY: tc.bypass}
		if p.mayProxyHF() != tc.hint {
			t.Errorf("unexpected proxy hint for %+v", tc)
		}
	}
}

func TestUpdateProxySettings(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, "goenv")
	t.Setenv("GOENV", env)
	t.Setenv("GOSUMDB", "sum.golang.org")
	t.Setenv("GONOSUMDB", "private.example")
	for _, name := range []string{"GONOPROXY", "GOPRIVATE", "GOPROXY"} {
		t.Setenv(name, "")
	}
	for _, tc := range []struct{ setting, want string }{
		{"", hf.Framework + ",private.example"},
		{"GONOPROXY=none\n", hf.Framework + ",none"},
		{"GONOPROXY=internal.example,git.example/*\n", hf.Framework + ",internal.example,git.example/*"},
		{"GONOPROXY=github.com/hyperf/*\n", "github.com/hyperf/*"},
	} {
		config := "GOPRIVATE=private.example\nGOPROXY=file:///proxy,off\n" + tc.setting
		if err := os.WriteFile(env, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := readUpdateProxy(t.Context(), dir)
		if err != nil || p.directHF() != tc.want || p.GOPROXY != "file:///proxy,off" {
			t.Fatalf("effective Go configuration: got %+v, %v, expected %q", p, err, tc.want)
		}
		out, err := updateGo(t.Context(), dir, p.directHF(), nil, "env", "GOPROXY", "GONOPROXY", "GOSUMDB", "GONOSUMDB")
		if err != nil || string(out) != "file:///proxy,off\n"+tc.want+"\nsum.golang.org\nprivate.example\n" {
			t.Fatalf("unexpected child proxy or checksum settings: %q, %v", out, err)
		}
		if b, err := os.ReadFile(env); err != nil || string(b) != config || os.Getenv("GONOPROXY") != "" {
			t.Fatal("overwrote Go configuration")
		}
	}
}

func TestUpdateForceAlias(t *testing.T) {
	for _, args := range [][]string{nil, {"--channel", "main"}, {"--channel=stable"}, {"--version", mainBuild}} {
		long, err := parseUpdate(append(args, "--force"))
		if err != nil || !long.force {
			t.Fatalf("expected --force with %v: %+v, %v", args, long, err)
		}
		short, err := parseUpdate(append([]string{"-f"}, args...))
		if err != nil || short != long {
			t.Errorf("-f with %v: got %+v, %v, want %+v", args, short, err, long)
		}
	}
}

func TestUpdateTargets(t *testing.T) {
	for _, tc := range []struct {
		version   string
		installed bool
		channel   string
	}{
		{mainBuild, true, "main"}, {"v1.2.3", true, "stable"}, {"v1.2.3-beta.1", true, ""},
		{"devel", false, ""}, {mainBuild, false, ""}, {"v1.2.3+dirty", false, ""},
	} {
		channel, err := (updateOptions{}).selectChannel(tc.version, tc.installed)
		if (tc.channel == "") != (err != nil) || channel != tc.channel {
			t.Errorf("%+v got %q %v", tc, channel, err)
		}
	}
	for _, tc := range []struct {
		channel, pin, current, target string
		valid, available              bool
	}{
		{"stable", "", "v1.0.0", mainBuild, false, false},
		{"stable", "", "v1.0.0", "v1.1.0-rc.1", false, false},
		{"main", "", mainBuild, mainBuild, true, false},
		{"stable", "", "v1.0.0", "v1.0.0", true, false},
		{"main", "", mainBuild, "v0.0.0-20261229063122-abcdef012345", true, true},
		{"stable", "", "v1.0.0", "v1.1.0", true, true},
		{"stable", "", "v1.0.0", "v0.9.0", false, false},
		{"version", "v0.9.0", "v1.0.0", "v0.9.0", true, true},
		{"version", "v0.9.0", "v1.0.0", "v1.1.0", false, false},
		{"main", "", "devel", "", false, false},
	} {
		r := updateReport{Current: tc.current, Channel: tc.channel, Target: tc.target}
		err := r.validate(tc.pin)
		if (err == nil) != tc.valid || r.Available != tc.available {
			t.Errorf("%+v got %+v %v", tc, r, err)
		}
	}
}

func TestUpdateIdentity(t *testing.T) {
	info := debug.BuildInfo{Path: hfPackage, Main: debug.Module{Path: hf.Framework, Version: mainBuild},
		Settings: []debug.BuildSetting{{Key: "GOOS", Value: runtime.GOOS}, {Key: "GOARCH", Value: runtime.GOARCH}}}
	if !(updateProgress{}).matchesHF(&info, mainBuild) {
		t.Fatal("rejected hf")
	}
	for _, change := range []func(*debug.BuildInfo){
		func(i *debug.BuildInfo) { i.Path = legacyHFPackage },
		func(i *debug.BuildInfo) { i.Path += "/extra" },
		func(i *debug.BuildInfo) { i.Main.Path = "github.com/hyperf/hyperf-go" },
		func(i *debug.BuildInfo) { i.Main.Replace = &debug.Module{} },
		func(i *debug.BuildInfo) { i.Main.Version = "v1.0.0" },
		func(i *debug.BuildInfo) { i.Settings = nil },
		func(i *debug.BuildInfo) {
			i.Settings = []debug.BuildSetting{{Key: "GOOS", Value: "other"}, {Key: "GOARCH", Value: runtime.GOARCH}}
		},
	} {
		bad := info
		change(&bad)
		if (updateProgress{}).matchesHF(&bad, mainBuild) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestUpdateInvocation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hf")
	if err := os.WriteFile(path, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkInvocation(path, path); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "hf")
	if err := os.Symlink(path, other); err != nil {
		t.Skip(err)
	}
	if err := checkInvocation(other, path); err == nil {
		t.Fatal("accepted a symlink")
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkInvocation(other, path); err == nil {
		t.Fatal("accepted a different executable")
	}
}

func TestUpdateGoCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := updateGo(ctx, t.TempDir(), "", nil, "list", "-m"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
