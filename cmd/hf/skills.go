package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/hyperf/hf"
	"github.com/hyperf/hf/internal/skills"
	"golang.org/x/mod/semver"
)

const (
	skillsScope          = " [--global|-g] [--agent codex|claude]"
	skillsTarget         = " [--version X.Y.Z] [--offline | --from FILE]"
	skillsUsage          = "hf skills" + skillsScope + " [--json]"
	skillsInstallUsage   = "hf skills install" + skillsScope + skillsTarget + " [--dry-run] [--json]"
	skillsUpdateUsage    = "hf skills update" + skillsScope + skillsTarget + " [--check | --dry-run] [--json]\nhf skills update --rollback" + skillsScope + " [--dry-run] [--json]"
	skillsUninstallUsage = "hf skills uninstall" + skillsScope + " [--dry-run] [--json]"
)

type skillOptions struct {
	action, agent, pin, from                       string
	global, offline, check, dryRun, json, rollback bool
}

func parseSkills(args []string) (skillOptions, error) {
	opts := skillOptions{agent: "codex"}
	invalid := errors.New("usage: hf skills [install|update|uninstall] [OPTIONS] (see hf help skills)")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		opts.action, args = args[0], args[1:]
		if !slices.Contains([]string{"install", "update", "uninstall"}, opts.action) {
			return opts, invalid
		}
	}
	flags := map[string]*bool{"--global": &opts.global, "--offline": &opts.offline, "--check": &opts.check,
		"--json": &opts.json, "--dry-run": &opts.dryRun, "--rollback": &opts.rollback}
	values := map[string]*string{"--agent": &opts.agent, "--version": &opts.pin, "--from": &opts.from}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg == "-g" {
			arg = "--global"
		}
		if b := flags[arg]; b != nil {
			if *b {
				return opts, invalid
			}
			*b = true
			continue
		}
		key, v, ok := strings.Cut(arg, "=")
		target := values[key]
		if target == nil {
			return opts, invalid
		}
		delete(values, key)
		if !ok && len(args) > 0 {
			v, args = args[0], args[1:]
		}
		if v == "" || strings.HasPrefix(v, "-") {
			return opts, invalid
		}
		*target = v
	}
	selecting := opts.offline || opts.from != "" || opts.pin != ""
	if opts.agent != "codex" && opts.agent != "claude" || opts.pin != "" && !skills.ValidVersion(opts.pin) ||
		opts.from != "" && opts.offline || opts.action != "update" && (opts.rollback || opts.check) ||
		opts.check && (opts.rollback || opts.dryRun || opts.offline || opts.from != "") ||
		selecting && (opts.action == "" || opts.action == "uninstall" || opts.rollback) ||
		opts.dryRun && opts.action == "" {
		return opts, invalid
	}
	if opts.rollback {
		opts.action = "rollback"
	}
	return opts, nil
}

func skillDir(o skillOptions) (string, error) {
	var dir string
	if o.global {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("skills: an absolute home directory is required")
		}
		dir, err = filepath.EvalSymlinks(home)
		if err != nil {
			return "", err
		}
	} else {
		root, mod, err := nearestModule(".")
		if err != nil {
			return "", err
		}
		isHF := mod.Module.Mod.Path == hf.Framework
		for _, dep := range mod.Require {
			isHF = isHF || dep.Mod.Path == hf.Framework
		}
		if !isHF {
			return "", errors.New("skills: the nearest go.mod is not an HF project (use -g for user installation)")
		}
		if home, err := os.UserHomeDir(); err == nil {
			if location, err := filepath.EvalSymlinks(home); err == nil && location == root {
				return "", errors.New("skills: project root coincides with home; use -g explicitly")
			}
		}
		dir = root
	}
	client := ".agents"
	if o.agent == "claude" {
		client = ".claude"
	}
	return filepath.Join(dir, client, "skills"), nil
}

type skillReport struct {
	Action           string          `json:"action"`
	Scope            string          `json:"scope"`
	Agent            string          `json:"agent"`
	Root             string          `json:"root"`
	Source           string          `json:"source,omitempty"`
	Status           string          `json:"status"`
	InstalledVersion string          `json:"installed_version"`
	TargetVersion    string          `json:"target_version"`
	Previous         string          `json:"previous_version,omitempty"`
	Pinned           bool            `json:"pinned"`
	UpdateAvailable  bool            `json:"update_available"`
	Names            []string        `json:"skills"`
	Changes          []skills.Change `json:"changes"`
	Conflicts        []string        `json:"conflicts"`
	OtherScope       string          `json:"other_scope_version,omitempty"`
	Notes            string          `json:"notes,omitempty"`
}

func (r *skillReport) installed(s skills.State) {
	r.Previous = s.Previous
	r.Pinned = false
	r.InstalledVersion = ""
	r.Names = []string{}
	if s.Installed != nil {
		r.InstalledVersion = s.Installed.Version
		r.Pinned = s.Installed.Pinned
		r.Names = skills.Names(s.Installed.Files)
	}
}

func (r *skillReport) execute(ctx context.Context, o skillOptions, client *http.Client) error {
	var err error
	r.Root, err = skillDir(o)
	if err != nil {
		return err
	}
	if o.action != "" && !o.check && !o.dryRun {
		if err = skills.Recover(ctx, r.Root); err != nil {
			return err
		}
	}
	current, err := skills.Inspect(r.Root)
	r.installed(current)
	r.Conflicts = append(r.Conflicts, current.Conflicts...)
	if err != nil && !(o.action == "install" && errors.Is(err, skills.ErrManifestOnly)) {
		if o.action == "" && len(current.Conflicts) > 0 {
			r.Action = "status"
			r.Status = "modified"
		}
		return err
	}
	if o.action == "" {
		r.Action = "status"
		r.Status = "not_installed"
		if current.Installed != nil {
			r.Status = "installed"
		}
		other := o
		other.global = !o.global
		if dir, e := skillDir(other); e == nil && dir != r.Root {
			if state, e := skills.Inspect(dir); e == nil && state.Installed != nil {
				r.OtherScope = state.Installed.Version
			}
		}
		return nil
	}
	explicitPin := o.pin != ""
	var target skills.Bundle
	if o.action == "install" || o.action == "update" {
		if o.action == "update" && current.Installed == nil {
			return errors.New("skills: no hf-managed installation in this scope. Use npx skills for an existing npx installation or hf skills install for a new installation")
		}
		if o.action == "install" && current.Installed != nil && !explicitPin && o.from == "" {
			// A checked-in manifest without its files must be restored exactly.
			o.pin = current.Installed.Version
		}
		if o.action == "update" && r.Pinned && o.pin == "" && !o.check {
			if o.from != "" {
				return errors.New("skills: specify --version to change a pinned installation")
			}
			r.TargetVersion = r.InstalledVersion
			r.Status = "pinned"
			return nil
		}
		target, err = r.resolve(ctx, o, client)
		if err != nil {
			return err
		}
		r.TargetVersion = target.Version
		r.UpdateAvailable = semver.Compare("v"+r.TargetVersion, "v"+r.InstalledVersion) > 0
		if o.check {
			r.Status = "checked"
			return nil
		}
	} else if o.rollback {
		r.Source = "backup"
		r.TargetVersion = current.Previous
	}
	state, err := skills.Apply(ctx, r.Root, o.action, target, explicitPin, o.dryRun)
	r.Changes = append(r.Changes, state.Changes...)
	r.Conflicts = append(r.Conflicts[:0], state.Conflicts...)
	if err != nil {
		return err
	}
	if o.dryRun {
		r.Status = "preview"
		return nil
	}
	actual, err := skills.Inspect(r.Root)
	if err != nil {
		return err
	}
	r.installed(actual)
	r.UpdateAvailable = false
	r.Status = map[string]string{"install": "installed", "update": "updated", "uninstall": "uninstalled", "rollback": "restored"}[o.action]
	if len(r.Changes) == 0 {
		r.Status = "unchanged"
	}
	return nil
}

func runSkills(ctx context.Context, w io.Writer, args []string, client *http.Client) error {
	if len(args) > 0 && (args[len(args)-1] == "--help" || args[len(args)-1] == "-h") {
		return writeHelp(w, append([]string{"skills"}, args[:len(args)-1]...))
	}
	o, err := parseSkills(args)
	report := skillReport{Action: o.action, Agent: o.agent, Scope: "project", Names: []string{}, Changes: []skills.Change{}, Conflicts: []string{}}
	if o.global {
		report.Scope = "global"
	}
	if err == nil {
		err = report.execute(ctx, o, client)
	}
	if err != nil && report.Status == "" {
		report.Status = "error"
	}
	if slices.Contains(args, "--json") {
		return errors.Join(err, json.NewEncoder(w).Encode(report))
	}
	if report.Root == "" {
		return err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "HF skills %s (%s, %s) %s\n", report.Status, report.Scope, report.Agent, report.Root)
	if report.InstalledVersion != "" {
		unit := "skills"
		if len(report.Names) == 1 {
			unit = "skill"
		}
		fmt.Fprintf(&out, "installed %s (%d %s)", report.InstalledVersion, len(report.Names), unit)
		if report.Pinned {
			out.WriteString(" [pinned]")
		}
		out.WriteByte('\n')
	}
	if report.Source != "" {
		fmt.Fprintln(&out, "source", report.Source)
	}
	if report.TargetVersion != "" {
		fmt.Fprintln(&out, "target", report.TargetVersion)
	}
	if o.check && err == nil {
		fmt.Fprintln(&out, "update available", report.UpdateAvailable)
	}
	if report.OtherScope != "" {
		fmt.Fprintln(&out, "also installed in other scope", report.OtherScope)
	}
	if report.Notes != "" {
		fmt.Fprintln(&out, report.Notes)
	}
	if o.action == "" || err == nil && !o.dryRun && !o.check {
		for _, name := range report.Names {
			fmt.Fprintln(&out, name)
		}
	}
	if o.dryRun {
		for _, change := range report.Changes {
			fmt.Fprintln(&out, change.Action, change.Path)
		}
	}
	for _, path := range report.Conflicts {
		fmt.Fprintln(&out, "conflict", path)
	}
	_, writeErr := io.WriteString(w, out.String())
	return errors.Join(err, writeErr)
}

func skillCommand(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return runSkills(ctx, os.Stdout, args, nil)
}
