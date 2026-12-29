package aop

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hyperf/hf/src/internal/aopcomments"
)

// Sync puts one comment block at the end of each active target file.
// A separate group leaves doc comments, source lines and directives in place.
func Sync(dir, pattern, mode string, flags []string) error {
	if mode != "clean" {
		o, err := NewOverlay(dir, flags)
		if err != nil {
			return err
		}
		defer o.Close()
		flags, err = o.Flags(flags)
		if err != nil {
			return err
		}
	}
	pkgs, err := listPackages(dir, flags, pattern)
	if err != nil {
		return err
	}
	generated := map[string]*bytes.Buffer{}
	if mode != "clean" {
		plans, err := plansFor(dir, flags, pkgs)
		if err != nil {
			return err
		}
		for _, p := range plans {
			if err = p.snapshots(generated); err != nil {
				return err
			}
		}
	}
	type change struct {
		path      string
		old, next []byte
		perm      os.FileMode
	}
	var changes []change
	for _, pkg := range pkgs {
		if pkg.DepOnly || pkg.Module == nil || !pkg.Module.Main {
			continue
		}
		for _, name := range slices.Concat(pkg.GoFiles, pkg.CgoFiles) {
			if name == virtualBinding && pkg.binding != "" {
				continue
			}
			path := filepath.Join(pkg.Dir, name)
			old, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			b := generated[path]
			if b == nil && !bytes.Contains(old, []byte(aopcomments.Begin)) {
				continue
			}
			base, err := stripSnapshots(path, old)
			if err != nil {
				return err
			}
			next := bytes.Clone(base)
			if b != nil {
				noLF := !bytes.HasSuffix(base, []byte("\n"))
				if noLF {
					next = append(next, '\n')
				}
				next = append(next, "\n"+aopcomments.Begin+"\n"...)
				if noLF {
					next = append(next, "// Original has no final newline\n"...)
				}
				next = append(next, b.Bytes()...)
				next = append(next, aopcomments.End+"\n"...)
			}
			if bytes.Equal(old, next) {
				continue
			}
			if mode == "check" {
				return fmt.Errorf("stale AOP snapshot: %s", path)
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Mode().Perm()&0222 == 0 {
				return fmt.Errorf("cannot rewrite %s", path)
			}
			changes = append(changes, change{path, old, next, info.Mode().Perm()})
		}
	}
	for _, c := range changes {
		f, err := os.CreateTemp(filepath.Dir(c.path), ".hf-aop-*")
		if err != nil {
			return err
		}
		tmp := f.Name()
		if err = f.Chmod(c.perm); err == nil {
			_, err = f.Write(c.next)
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			if now, e := os.ReadFile(c.path); e != nil || !bytes.Equal(now, c.old) {
				err = fmt.Errorf("source changed during sync: %s", c.path)
			} else {
				err = os.Rename(tmp, c.path)
			}
		}
		if err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

func stripSnapshots(path string, data []byte) ([]byte, error) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, path, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	ignored, err := aopcomments.Filter(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, g := range file.Comments {
		if !ignored[g.List[0]] {
			continue
		}
		start := fs.PositionFor(g.Pos(), false).Offset
		end := fs.PositionFor(g.End(), false).Offset
		if start < 2 || string(data[start-2:start]) != "\n\n" || len(bytes.TrimSpace(data[end:])) > 0 {
			return nil, fmt.Errorf("unexpected AOP snapshot location in %s", path)
		}
		if len(g.List) > 2 && g.List[1].Text == "// Original has no final newline" {
			return data[:start-2], nil
		}
		return data[:start-1], nil
	}
	return data, nil
}

func (p plan) snapshots(out map[string]*bytes.Buffer) error {
	targets := slices.DeleteFunc(p.targets, func(t target) bool { return !t.woven() })
	if len(targets) == 0 {
		return nil
	}
	data, _, err := p.entries(targets)
	if err != nil {
		return err
	}
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "entries.go", data, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	i := 0
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		// Private annotation bridges follow the target wrappers.
		if i == len(targets) {
			break
		}
		t := targets[i]
		i++
		path := t.file.path
		if !filepath.IsAbs(path) {
			return fmt.Errorf("expected absolute source path %s", path)
		}
		if strings.HasSuffix(path, ".cgo1.go") {
			return fmt.Errorf("cannot sync generated cgo input %s", path)
		}
		if out[path] == nil {
			out[path] = new(bytes.Buffer)
		}
		b := out[path]
		for _, chain := range withInstances([]target{t}) {
			if len(chain.hooks) == 0 {
				continue
			}
			var names []string
			for _, h := range chain.hooks {
				names = append(names, fmt.Sprintf("%s (%d, %s)", h.name, h.priority, h.kind))
			}
			fmt.Fprintf(b, "// Woven order%s: %s\n", chain.suffix, strings.Join(names, " -> "))
		}
		var code bytes.Buffer
		if meta := metadataDecl(f, t.decl.Name.Name+"Meta"); meta != nil {
			if err := format.Node(&code, fs, meta); err != nil {
				return err
			}
			code.WriteByte('\n')
		}
		if err := format.Node(&code, fs, fn); err != nil {
			return err
		}
		for _, line := range strings.Split(code.String(), "\n") {
			fmt.Fprintf(b, "// %s\n", line)
		}
	}
	return nil
}
