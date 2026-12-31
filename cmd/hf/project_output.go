package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/hyperf/hf/internal/compiler"
)

// Only project commands opt into the envelope. Application arguments and
// older JSON interfaces never pass through this parser.
type projectOutput struct {
	command  string
	text     io.Writer
	data     any
	warnings []string
}

func projectCommand(command string, args []string, run func(*projectOutput, []string) error) error {
	index := slices.Index(args, "--json")
	if index < 0 {
		return run(&projectOutput{command: command, text: os.Stdout}, args)
	}
	out := &projectOutput{command: command, text: io.Discard}
	// Every new option takes a value. Removing --json must not turn
	// "new --preset --json minimal demo" into a valid invocation.
	missingValue := command == "new" && index > 0 && strings.HasPrefix(args[index-1], "-") &&
		!strings.Contains(args[index-1], "=")
	var err error
	if missingValue || slices.Contains(args[index+1:], "--json") || slices.Contains(args[:index], "--") {
		err = out.invalidArguments(errors.New(usage))
	} else {
		err = run(out, slices.Delete(slices.Clone(args), index, index+1))
	}
	return writeJSONResult(os.Stdout, command, out.data, projectDiagnostic(err))
}

func (o *projectOutput) invalidArguments(err error) error {
	return diagnostic("invalid_arguments", "Invalid command arguments.", "Check the syntax with hf help "+o.command+".", err)
}

func destinationExists(err error) error {
	return diagnostic("destination_exists", "The destination already exists.", "Choose a new directory or move the previous output aside.", err)
}

func dependencyFailure(err error) error {
	return diagnostic("dependency_unavailable", "Could not resolve the project dependencies.", "Check module access, versions and local replacements.", err)
}

// Go diagnostics can contain source lines and authenticated proxy URLs.
// Match only well-known tool failures, never copy their text into a report.
func projectDiagnostic(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, compiler.ErrMissingProvider) {
		return diagnostic("framework_incompatible", "The selected HF runtime lacks config/provider.", "Use a matching CLI and runtime, then run hf generate.", err)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return diagnostic("go_unavailable", "Go was not found.", "Install Go 1.26.0 or newer and check PATH.", err)
	}
	var wrapper interface{ StaleLocalWrapper() }
	if errors.Is(err, compiler.ErrStaleAssembly) || errors.As(err, &wrapper) {
		return diagnostic("stale_assembly", "Generated assembly is missing or stale.", "Run hf generate in the project directory.", err)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		text := err.Error()
		switch {
		case strings.Contains(text, "requires go >="), strings.Contains(text, "toolchain not available"):
			return diagnostic("go_incompatible", "The selected Go toolchain is incompatible.", "Select a Go version that satisfies the module and workspace requirements.", err)
		case strings.Contains(text, "no required module provides package"), strings.Contains(text, "missing go.sum entry"),
			strings.Contains(text, "replacement directory"), strings.Contains(text, "module lookup disabled"),
			strings.Contains(text, "cannot find module providing package"):
			return dependencyFailure(err)
		}
	}
	return err
}

type assemblyResult struct {
	Dir          string   `json:"dir"`
	Declarations int      `json:"declarations"`
	Constructors int      `json:"constructors"`
	Warnings     []string `json:"warnings,omitempty"`
}

func (o *projectOutput) assembly(dir string, plan *compiler.Plan) error {
	o.data = assemblyResult{dir, len(plan.Entries), len(plan.Construction), o.warnings}
	_, err := fmt.Fprintf(o.text, "%s: %d declarations, %d constructors\n", dir, len(plan.Entries), len(plan.Construction))
	return err
}

func (o *projectOutput) checkProject(args []string) error {
	if o.command == "doctor" && len(args) == 1 && args[0] == "--system" {
		return o.system()
	}
	dir := "."
	if len(args) > 1 || len(args) == 1 && (args[0] == "" || strings.HasPrefix(args[0], "-")) {
		return o.invalidArguments(errors.New(usage))
	}
	if len(args) == 1 {
		dir = args[0]
	}
	dir = appRoot(dir)
	if o.command == "doctor" {
		return o.doctor(dir)
	}
	plan, err := compiler.Generate(dir, true)
	if err != nil {
		return assemblyFailure(err)
	}
	if _, err := o.checkAOP(dir); err != nil {
		return assemblyFailure(err)
	}
	return o.assembly(dir, plan)
}

func assemblyFailure(err error) error {
	return diagnostic("assembly_failed", "Could not check the application assembly.", "Check the project directory, source declarations and dependencies.", err)
}
