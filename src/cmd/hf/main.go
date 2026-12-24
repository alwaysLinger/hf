package main

import (
	"context"
	"os/signal"
	"syscall"
	"time"

	"encoding/json"
	"errors"
	"fmt"
	"github.com/huangdijia/hyperf-go/src/process"
	"github.com/huangdijia/hyperf-go/src/watcher"
	"os"
	"path/filepath"

	bundle "github.com/huangdijia/hyperf-go/src"
	"github.com/huangdijia/hyperf-go/src/internal/compiler"
	"github.com/huangdijia/hyperf-go/src/weaving"
)

const usage = "hf new DIR [MODULE] | hf generate [DIR] | hf check [DIR] | hf inspect [DIR] | hf weave [PACKAGE] | hf weave-check [PACKAGE] | hf watch DIR -- COMMAND [ARG...]"

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "watch" {
		if len(args) < 4 || args[2] != "--" {
			return errors.New(usage)
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err := watcher.Run(ctx, watcher.Config{Root: args[1], Interval: 300 * time.Millisecond, Debounce: 500 * time.Millisecond, Child: process.Config{Path: args[3], Args: args[4:], Stdout: os.Stdout, Stderr: os.Stderr}})
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	dir := "."
	if len(args) > 1 {
		dir = args[1]
	}
	if len(args) > 2 && args[0] != "new" {
		return errors.New(usage)
	}
	check := false
	switch args[0] {
	case "new":
		if len(args) < 2 || len(args) > 3 {
			return errors.New(usage)
		}
		module := "example.org/orders"
		if len(args) == 3 {
			module = args[2]
		}
		if err := bundle.Create(dir, module); err != nil {
			return err
		}
	case "generate":
	case "check", "inspect":
		check = true
	case "weave", "weave-check":
		return weaving.Generate(dir, args[0] == "weave-check")
	default:
		return errors.New(usage)
	}
	// Accept the repository root as well as ordinary generated project roots.
	if args[0] != "new" {
		if _, e := os.Stat(filepath.Join(dir, "modules")); os.IsNotExist(e) {
			if info, e := os.Stat(filepath.Join(dir, "src", "modules")); e == nil && info.IsDir() {
				dir = filepath.Join(dir, "src")
			}
		}
	}
	p, err := compiler.Generate(dir, check)
	if err != nil {
		return err
	}
	if args[0] == "inspect" {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(p)
	}
	fmt.Printf("%s: %d declarations, %d constructors\n", dir, len(p.Entries), len(p.Construction))
	return nil
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
