// Command apicheck snapshots the statically exported surface of the framework
// using the selected Go compiler. Run at the module root or pass -root.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const prefix = "github.com/huangdijia/hyperf-go/src"

type unit struct{ ImportPath, Name, Export string }

func public(u unit) bool {
	if u.Name == "main" {
		return false
	}
	if u.ImportPath == prefix {
		return true
	}
	p, ok := strings.CutPrefix(u.ImportPath, prefix+"/")
	if !ok {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "archive", "cmd", "labs", "internal", "fixtures", "example", "external", "modules", "wired":
			return false
		}
	}
	return true
}

func signatures(pkg *types.Package) []string {
	var lines []string
	qual := func(p *types.Package) string {
		if p == pkg {
			return ""
		}
		return strings.TrimPrefix(p.Path(), prefix+"/")
	}
	describe := func(t types.Type) string { return types.TypeString(t, qual) }
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		text := types.ObjectString(obj, qual)
		switch x := obj.(type) {
		case *types.Const:
			text += " = " + x.Val().ExactString()
		case *types.TypeName:
			if !x.IsAlias() {
				t := x.Type().(*types.Named)
				var params []string
				for i := 0; i < t.TypeParams().Len(); i++ {
					param := t.TypeParams().At(i)
					params = append(params, param.Obj().Name()+" "+describe(param.Constraint()))
				}
				text = "type " + name
				if len(params) > 0 {
					text += "[" + strings.Join(params, ", ") + "]"
				}
				switch def := t.Underlying().(type) {
				case *types.Struct:
					text += " struct"
					for i := 0; i < def.NumFields(); i++ {
						field := def.Field(i)
						if !field.Exported() {
							continue
						}
						line := "field " + name + "." + field.Name() + " " + describe(field.Type())
						if field.Embedded() {
							line += " embedded"
						}
						if tag := def.Tag(i); tag != "" {
							line += " " + tag
						}
						lines = append(lines, line)
					}
				default:
					text += " " + describe(def)
				}
				for i := 0; i < t.NumMethods(); i++ {
					if m := t.Method(i); m.Exported() {
						lines = append(lines, types.ObjectString(m, qual))
					}
				}
			}
		}
		lines = append(lines, text)
	}
	slices.Sort(lines)
	return lines
}

func snapshot(root string) ([]byte, error) {
	cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-export", "-json=ImportPath,Name,Export", "./src/...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	exports := map[string]string{}
	var paths []string
	for dec.More() {
		var u unit
		if err = dec.Decode(&u); err != nil {
			return nil, err
		}
		exports[u.ImportPath] = u.Export
		if public(u) {
			paths = append(paths, u.ImportPath)
		}
	}
	slices.Sort(paths)
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(p string) (io.ReadCloser, error) { return os.Open(exports[p]) })
	var lines []string
	for _, path := range paths {
		pkg, err := imp.Import(path)
		if err != nil {
			return nil, err
		}
		for _, s := range signatures(pkg) {
			lines = append(lines, strings.TrimPrefix(path, "github.com/huangdijia/hyperf-go/")+"\t"+s)
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("no public packages under %s", root)
	}
	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

func run() error {
	root := flag.String("root", ".", "source checkout to inspect")
	check := flag.String("check", "", "compare to a committed snapshot")
	flag.Parse()
	data, err := snapshot(*root)
	if err != nil {
		return err
	}
	if *check == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	expected, err := os.ReadFile(*check)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return fmt.Errorf("public API differs from %s; generate a separate snapshot and review the diff", filepath.Base(*check))
	}
	fmt.Printf("public API matches %s (%d declarations and fields)\n", filepath.Base(*check), bytes.Count(data, []byte("\n")))
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
