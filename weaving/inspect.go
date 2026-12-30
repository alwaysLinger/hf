package weaving

import (
	"bytes"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
)

// Binding describes one advice in the proposed wrapper. File and Line identify
// the private method in the selected package.
type Binding struct {
	Target, Advice string
	Priority       int64
	File           string
	Line           int
}

// Inspection compares the selected declarations with the local wrapper.
// State is "none" (no declarations or output), "current", "missing", "stale",
// or "orphan" (generated output without active targets). Bindings lists each
// target's proposed advice in execution order, even for missing or stale output.
type Inspection struct {
	State    string
	Bindings []Binding
}

// Inspect checks the active GoFiles reported by go list for one local package.
// It validates the proposed wrappers in memory and never repairs or removes
// output. Dependency resolution inherits the current Go environment. Select
// files in the same build configuration and use readonly or vendor mode.
func Inspect(dir string, files []string) (Inspection, error) {
	actual, err := readOutput(filepath.Join(dir, filename))
	if err != nil {
		return Inspection{}, err
	}
	u, err := collectFiles(dir, files)
	if err != nil {
		return Inspection{}, err
	}
	if len(u.targets) == 0 {
		switch {
		case actual != nil:
			return Inspection{State: "orphan"}, nil
		case len(u.rules) != 0:
			return Inspection{}, fmt.Errorf("no %s targets in %s", marker, dir)
		default:
			return Inspection{State: "none"}, nil
		}
	}

	var report Inspection
	expected, err := u.generate(dir, &report)
	if err != nil {
		return Inspection{}, err
	}
	switch {
	case actual == nil:
		report.State = "missing"
	case !slices.Contains(files, filename) || !bytes.Equal(actual, expected):
		report.State = "stale"
	default:
		report.State = "current"
	}
	return report, nil
}

func (report *Inspection) add(t target, receiver string, pos token.Position) {
	for _, a := range t.chain {
		report.Bindings = append(report.Bindings, Binding{
			Target: receiver + "." + t.public, Advice: a.name, Priority: a.priority,
			File: filepath.Base(pos.Filename), Line: pos.Line,
		})
	}
}
