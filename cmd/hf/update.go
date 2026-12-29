package main

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/hyperf/hf"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

const hfPackage = hf.Framework + "/cmd/hf"
const legacyHFPackage = hf.Framework + "/src/cmd/hf"

var (
	errLegacyHFBackup = errors.New("legacy hf backup")
	errUnsafeHFBackup = errors.New("leave the backup in place and verify its origin")
)

const updateUsage = `hf update [--check [--json] | --force | -f] [--direct] [--channel main|stable | --version VERSION]
hf update --rollback`

type updateOptions struct {
	check, json, rollback, force, direct bool
	channel, pin                         string
}

func exactHFVersion(v string) bool {
	return v != "" && module.CanonicalVersion(v) == v && semver.Build(v) == "" && module.Check(hf.Framework, v) == nil
}

func parseUpdate(args []string) (updateOptions, error) {
	var opts updateOptions
	invalid := errors.New(updateUsage)
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--check":
			opts.check = true
		case "--json":
			opts.json = true
		case "--force", "-f":
			opts.force = true
		case "--direct":
			opts.direct = true
		case "--rollback":
			opts.rollback = true
		default:
			name, value, ok := strings.Cut(arg, "=")
			if !ok && len(args) > 0 {
				value, args = args[0], args[1:]
			}
			switch {
			case name == "--channel" && opts.channel == "" && (value == "main" || value == "stable"):
				opts.channel = value
			case name == "--version" && opts.pin == "" && exactHFVersion(value):
				opts.pin = value
			default:
				return opts, invalid
			}
		}
	}
	if opts.json && !opts.check || opts.pin != "" && opts.channel != "" ||
		opts.force && (opts.check || opts.rollback) ||
		opts.rollback && (opts.check || opts.direct || opts.pin != "" || opts.channel != "") {
		return opts, invalid
	}
	return opts, nil
}

// Go stores a resolved pseudo-version, not the branch originally requested.
// A local VCS build may have the same version but lacks the module checksum.
func (o updateOptions) selectChannel(current string, installed bool) (string, error) {
	switch {
	case o.pin != "":
		return "version", nil
	case o.channel != "":
		return o.channel, nil
	case installed && exactHFVersion(current):
		if module.IsPseudoVersion(current) {
			return "main", nil
		}
		if semver.Prerelease(current) == "" {
			return "stable", nil
		}
	}
	return "", errors.New("cannot infer an update channel for this build; specify --channel main, --channel stable or --version VERSION")
}

type updateReport struct {
	Current   string `json:"current"`
	Target    string `json:"target"`
	Channel   string `json:"channel"`
	Path      string `json:"path"`
	Available bool   `json:"update_available"`
}

func (r *updateReport) validate(pin string) error {
	if !exactHFVersion(r.Target) || pin != "" && r.Target != pin {
		return errors.New("unexpected hf module version")
	}
	// Go's @latest also falls back to pre-releases and untagged commits.
	if r.Channel == "stable" && semver.Prerelease(r.Target) != "" {
		return errors.New("no stable hf release available")
	}
	if pin == "" && exactHFVersion(r.Current) && semver.Compare(r.Target, r.Current) < 0 {
		return fmt.Errorf("refusing to downgrade %s to %s automatically; use --version %s", r.Current, r.Target, r.Target)
	}
	r.Available = r.Current != r.Target
	return nil
}

// Read Go's effective settings, including GOENV and the GOPRIVATE default.
// Keep these separate from updateReport: a proxy URL may contain credentials.
type updateProxy struct {
	GOPROXY, GONOPROXY string
}

func readUpdateProxy(ctx context.Context, dir string) (updateProxy, error) {
	data, err := updateGo(ctx, dir, "", nil, "env", "-json", "GOPROXY", "GONOPROXY")
	if err != nil {
		return updateProxy{}, err
	}
	var p updateProxy
	if json.Unmarshal(data, &p) != nil {
		return updateProxy{}, errors.New("cannot read Go module proxy settings")
	}
	return p, nil
}

func (p updateProxy) directHF() string {
	if p.GONOPROXY == "" {
		return hf.Framework
	}
	if module.MatchPrefixPatterns(p.GONOPROXY, hf.Framework) {
		return p.GONOPROXY
	}
	return hf.Framework + "," + p.GONOPROXY
}

func (p updateProxy) mayProxyHF() bool {
	if module.MatchPrefixPatterns(p.GONOPROXY, hf.Framework) {
		return false
	}
	// Go stops at the first "direct" or "off" in either kind of chain.
	for _, entry := range strings.FieldsFunc(p.GOPROXY, func(r rune) bool { return r == ',' || r == '|' }) {
		if first := strings.TrimSpace(entry); first != "" {
			return first != "direct" && first != "off"
		}
	}
	return false
}

// Keep all Go work out of the application. Preserve the user's module proxy,
// credentials and checksum policy. Never echo Go stderr containing proxy URLs.
func updateGo(ctx context.Context, dir, noProxy string, stderr io.Writer, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Stderr = stderr
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GO111MODULE=on", "GOFLAGS=",
		"GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOBIN="+dir)
	if noProxy != "" {
		cmd.Env = append(cmd.Env, "GONOPROXY="+noProxy)
	}
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		err = fmt.Errorf("go %s failed: %w (check the Go toolchain, module access, checksum settings and free space)", args[0], err)
		if noProxy != "" {
			return nil, fmt.Errorf("direct HF update: %w", err)
		}
		return nil, err
	}
	return out, nil
}

func (r *updateReport) resolve(ctx context.Context, dir, pin, noProxy string) error {
	query := r.Channel
	if query == "stable" {
		query = "latest"
	}
	if pin != "" {
		query = pin
	}
	data, err := updateGo(ctx, dir, noProxy, nil, "list", "-m", "-json", hf.Framework+"@"+query)
	if err != nil {
		return err
	}
	var mod struct {
		Path, Version  string
		Replace, Error json.RawMessage
	}
	if json.Unmarshal(data, &mod) != nil || mod.Path != hf.Framework || mod.Replace != nil || mod.Error != nil {
		return errors.New("unexpected hf module metadata")
	}
	r.Target = mod.Version
	return r.validate(pin)
}

func checkInvocation(name, path string) error {
	entry, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	called, err := os.Lstat(entry)
	if err != nil {
		return err
	}
	actual, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !called.Mode().IsRegular() || !os.SameFile(called, actual) || filepath.Base(path) != "hf" {
		return errors.New("run the installed hf directly, without symlinks or aliases")
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	for _, part := range []string{"/Cellar/", "/homebrew/", "/nix/store/", "/snap/", "/usr/bin/", "/.asdf/", "/mise/installs/"} {
		if strings.Contains(dir+"/", part) {
			return errors.New("managed hf installation: use your package manager")
		}
	}
	return nil
}

func (p updateProgress) matchesHF(info *debug.BuildInfo, target string) bool {
	return p.matchesHFEntry(info, hfPackage, target)
}

func (p updateProgress) matchesHFEntry(info *debug.BuildInfo, entry, target string) bool {
	if info.Path != entry || info.Main.Path != hf.Framework || info.Main.Replace != nil {
		return false
	}
	p.verification(1)
	if target != "" && info.Main.Version != target {
		return false
	}
	p.verification(2)
	var goos, arch string
	for _, s := range info.Settings {
		switch s.Key {
		case "GOOS":
			goos = s.Value
		case "GOARCH":
			arch = s.Value
		}
	}
	return goos == runtime.GOOS && arch == runtime.GOARCH
}

// Verify provenance before invoking the executable. A backup may also be a
// locally built or stamped distribution whose version is set by the linker.
func (p updateProgress) verifyHF(ctx context.Context, path, target string) (string, error) {
	p.verification(0)
	if p.tty {
		defer fmt.Fprintln(p.out)
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil || !p.matchesHF(info, target) {
		return "", errors.New("unexpected hf executable, module, version or platform")
	}
	if target == "" && info.Main.Sum != "" {
		target = info.Main.Version
	}
	p.verification(3)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Dir = filepath.Dir(path)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	fields := strings.Fields(string(out))
	if err != nil || len(fields) != 4 || fields[0] != "hf" || target != "" && fields[1] != target ||
		fields[2] != info.GoVersion || fields[3] != runtime.GOOS+"/"+runtime.GOARCH {
		return "", errors.New("hf version self-check failed")
	}
	p.verification(4)
	return fields[1], nil
}

const updateHelp = `Update the hf executable only. Application files and installed skills stay unchanged.
--check       Resolve and display the target without installing it.
--json        Print the check result as JSON.
--direct      Bypass the Go module proxy for HF only during this check or install.
--force, -f   Reinstall even if the target version is already installed.
--channel     Follow main or stable. Local and preview builds require an explicit target.
--version     Use an exact Go module version or pseudo-version. Downgrades are allowed.
--rollback    Swap hf with .hf.previous offline, without Go.

Replace COMMIT with its hash, then use the returned version for VERSION.
  GOWORK=off go list -m -f '{{.Version}}' ` + hf.Framework + `@COMMIT
  hf update --check --version VERSION
  hf update --version VERSION

Each successful hf update, including -f, replaces the single backup.
Rollback requires a compatible ` + hfPackage + ` build for this platform.`

func update(args []string) error {
	opts, err := parseUpdate(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	path, err := os.Executable()
	if err != nil {
		return err
	}
	original, err := os.Stat(path)
	if err != nil {
		return err
	}
	r := updateReport{Path: path, Current: cliVersion()}
	var noProxy string
	var progress updateProgress
	if !opts.check && !opts.rollback {
		progress = newUpdateProgress()
	}
	if !opts.rollback {
		info, ok := debug.ReadBuildInfo()
		installed := version != "" || ok && info.Main.Sum != "" && info.Path == hfPackage &&
			info.Main.Path == hf.Framework && info.Main.Replace == nil
		r.Channel, err = opts.selectChannel(r.Current, installed)
		if err != nil {
			return err
		}
		progress.step(1, "Resolving version")
		dir, err := os.MkdirTemp("", "hf-query-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if opts.direct {
			proxy, err := readUpdateProxy(ctx, dir)
			if err != nil {
				return fmt.Errorf("cannot configure direct HF access: %w", err)
			}
			noProxy = proxy.directHF()
		}
		if err = r.resolve(ctx, dir, opts.pin, noProxy); err != nil {
			return err
		}
		if opts.json {
			return json.NewEncoder(os.Stdout).Encode(r)
		}
		fmt.Printf("hf %s -> %s (%s) %s\n", r.Current, r.Target, r.Channel, r.Path)
		if !r.Available && !opts.force {
			fmt.Println("already up to date")
			if r.Channel == "main" && !opts.direct {
				if proxy, err := readUpdateProxy(ctx, dir); err == nil && proxy.mayProxyHF() {
					fmt.Println("The Go module proxy may have cached an older main. To check the source directly, run hf update --check --channel main --direct")
				}
			}
			return nil
		}
		if opts.check {
			fmt.Println("update available")
			return nil
		}
	}
	if err = checkInvocation(os.Args[0], path); err == nil {
		err = checkHFPath(path)
	}
	if err != nil {
		// Reinstalling leaves a blocked backup in place.
		if opts.rollback || errors.Is(err, errLegacyHFBackup) || errors.Is(err, errUnsafeHFBackup) {
			return err
		}
		return fmt.Errorf("%w; use your installer or run go install %s@%s in a user-owned GOBIN", err, hfPackage, r.Target)
	}
	var candidate string
	if !opts.rollback {
		tmp, err := os.MkdirTemp(filepath.Dir(path), ".hf-build-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		var cache string
		if progress.tty {
			// Archive size is optional. Go alone resolves and verifies the download.
			if out, err := updateGo(ctx, tmp, "", nil, "env", "GOMODCACHE"); err == nil {
				cache = strings.TrimSpace(string(out))
			}
		}
		err = progress.build(cache, r.Target, func(status *buildProgress) error {
			_, err := updateGo(ctx, tmp, noProxy, status, "install", "-v", "-trimpath", hfPackage+"@"+r.Target)
			return err
		})
		if err != nil {
			return err
		}
		candidate = filepath.Join(tmp, "hf")
		if _, err = progress.verifyHF(ctx, candidate, r.Target); err != nil {
			return err
		}
	}
	progress.step(4, "Backing up and replacing hf")
	var installed string
	err = replaceHF(ctx, path, candidate, original, func(file string) error {
		progress.step(5, "Checking installed hf")
		v, err := (updateProgress{}).verifyHF(ctx, file, r.Target)
		if err == nil && installed != "" && installed != v {
			return errors.New("hf version changed during rollback")
		}
		installed = v
		return err
	})
	if err != nil {
		return err
	}
	fmt.Printf("installed hf %s at %s\nbackup: %s\n", installed, path, filepath.Join(filepath.Dir(path), ".hf.previous"))
	return nil
}
