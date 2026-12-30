package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hyperf/hf/internal/compiler"
	"golang.org/x/mod/modfile"
)

func orderedKeys[V any](a, b map[string]V) []string {
	names := slices.AppendSeq(slices.Collect(maps.Keys(a)), maps.Keys(b))
	slices.Sort(names)
	return slices.Compact(names)
}

func (p *changePlan) compare(kind string, before, after map[string]string, showRetained bool) {
	for _, name := range orderedKeys(before, after) {
		a, was := before[name]
		b, now := after[name]
		action := "modified"
		switch {
		case !was:
			action = "added"
		case !now:
			action = "removed"
		case a == b:
			if !showRetained {
				continue
			}
			action = "retained"
		}
		// File hashes are for comparison only. Never expose configuration, help
		// strings, or file contents in the report.
		if kind == "file" || kind == "command" {
			a, b = "", ""
		}
		p.Changes = append(p.Changes, planChange{Kind: kind, Name: name, Action: action, Before: a, After: b})
	}
}

func requirements(mod *modfile.File) map[string]string {
	deps := map[string]string{}
	for _, r := range mod.Require {
		deps[r.Mod.Path] = r.Mod.Version
	}
	if mod.Go != nil {
		deps["go"] = mod.Go.Version
	}
	if mod.Toolchain != nil {
		deps["toolchain"] = mod.Toolchain.Name
	}
	return deps
}

func activeComponents(plan *compiler.Plan) map[string]string {
	components := map[string]string{}
	for id, c := range plan.Catalog {
		v := c.Version
		if c.Replacement != "" {
			v = c.Replacement
		} else if v == "" {
			v = "unknown"
		}
		components[id] = v
	}
	return components
}

func activeCommands(plan *compiler.Plan) (map[string]string, error) {
	h, err := applicationHelp(plan)
	if err != nil {
		return nil, err
	}
	commands := map[string]string{}
	for _, c := range h.Commands {
		commands[c.Name] = strings.Join([]string{c.Summary, c.Usage, c.Example}, "\x00")
	}
	return commands, nil
}

// Compare published settings in place. They do not belong in the build copy.
func (p *changePlan) retainedConfig(root string, before, after *compiler.Plan) error {
	dir := root
	for _, part := range []string{"config", "components"} {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || !info.IsDir() {
			return errors.New("cannot inspect component configuration")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	templates := map[string]string{}
	for _, plan := range []*compiler.Plan{before, after} {
		for _, c := range plan.Catalog {
			if c.Mount != "" {
				templates["config/components/"+c.Mount+".json"] = c.Template
			}
		}
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		if !file.Type().IsRegular() {
			return errors.New("expected regular component configuration")
		}
		name := "config/components/" + file.Name()
		p.add("config", name, "retained")
		template, ok := templates[name]
		if !ok {
			p.Notes = append(p.Notes, name+" has no known template.")
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		var expected bytes.Buffer
		if err = json.Indent(&expected, []byte(template), "", "  "); err != nil {
			return err
		}
		expected.WriteByte('\n')
		if !bytes.Equal(expected.Bytes(), data) {
			p.Notes = append(p.Notes, name+" differs from the published template. Preserve local settings.")
		}
	}
	return nil
}

func (p *changePlan) component(root string, mod *modfile.File, verb, id, version string) error {
	for _, r := range mod.Replace {
		if r.New.Version == "" && !filepath.IsLocal(r.New.Path) && !filepath.IsAbs(r.New.Path) {
			return diagnostic("external_replacement", "A relative replacement points outside the project.", "Use an isolated copy containing the replacement to avoid resolving a different module.", nil)
		}
	}
	return withPlanTemp(root, func(ctx context.Context, tmp string) error {
		return p.componentCopy(ctx, root, tmp, mod, verb, id, version)
	})
}

func (p *changePlan) componentCopy(ctx context.Context, root, tmp string, mod *modfile.File, verb, id, version string) error {
	copyRoot := filepath.Join(tmp, "application")
	original, err := projectFiles(root, copyRoot)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.Notes = append(p.Notes, "Preview uses a private copy without .git, dist/, runtime configuration or mounted secrets. Go may update external caches. Review again if inputs change.")
	// Even go env can create telemetry files. Isolate counters before the
	// first Go invocation without changing the user's Go environment file.
	if err := os.WriteFile(filepath.Join(tmp, "mode"), []byte("off\n"), 0600); err != nil {
		return err
	}
	settings := [][2]string{{"TEST_TELEMETRY_DIR", tmp}}
	return withQueryGo(copyRoot, settings, func() error {
		cache, err := goOutput(copyRoot, "env", "-json", "GOCACHE", "GOMODCACHE", "GOTMPDIR", "GOPATH")
		if err != nil {
			return err
		}
		var locations map[string]string
		if err = json.Unmarshal(cache, &locations); err != nil {
			return err
		}
		for _, paths := range locations {
			for _, path := range filepath.SplitList(paths) {
				if !outsideProject(root, path) {
					return diagnostic("unsafe_cache", "A Go cache or temporary path is inside the project.", "Choose external cache and temporary directories.", nil)
				}
			}
		}
		before, err := compiler.Generate(copyRoot, true)
		if err != nil {
			var conflict *compiler.ComponentVersionError
			if errors.As(err, &conflict) {
				return conflict
			}
			return diagnostic("assembly_failed", "Cannot verify the original assembly.", "Check dependencies and run hf check in the application directory.", nil)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Report exactly the plan that wrote this isolated copy. Actual changes
		// always run applyComponent again on the live project.
		after, err := applyComponent(io.Discard, copyRoot, verb, id, version)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		revised, err := projectFiles(copyRoot, "")
		if err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(copyRoot, "go.mod"))
		if err != nil {
			return err
		}
		selected, err := modfile.Parse("go.mod", data, nil)
		if err != nil {
			return err
		}
		a, err := activeCommands(before)
		if err != nil {
			return err
		}
		b, err := activeCommands(after)
		if err != nil {
			return err
		}
		p.compare("file", original, revised, false)
		p.compare("module", requirements(mod), requirements(selected), false)
		first := len(p.Changes)
		p.compare("component", activeComponents(before), activeComponents(after), true)
		for i := first; i < len(p.Changes); i++ {
			c := &p.Changes[i]
			entry, active := after.Catalog[c.Name]
			if !active {
				entry = before.Catalog[c.Name]
			}
			c.Via = entry.ImportedBy
		}
		p.compare("command", a, b, false)
		p.compare("entry", before.EntryBindings(), after.EntryBindings(), false)
		p.Notes = append(p.Notes, "Components include transitive registrations. Removing a registration does not run go mod tidy or delete configuration.")
		return p.retainedConfig(root, before, after)
	})
}
