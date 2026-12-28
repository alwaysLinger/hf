package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hyperf/hf/src/internal/compiler"
	"github.com/hyperf/hf/src/process"
	"github.com/hyperf/hf/src/watcher"
	"github.com/hyperf/hf/src/weaving"
)

const usage = `hf new [--preset orders|minimal|service] [--with rpc,orm,cache,queue,schedule,metrics,database,redis,sentry] [--require VERSION] DIR [MODULE]
hf build [DIR]
hf make module NAME [DIR]
hf make service NAME [DIR]
hf make component NAME [DIR]
hf component add|remove IMPORT_PATH [DIR]
hf component install IMPORT_PATH@VERSION [DIR]
hf component list|check [DIR]
hf component publish IMPORT_PATH [DIR]
hf explain COMMAND|SYMBOL|"METHOD /path"|"rpc METHOD"|"job NAME"|"options PATH" [DIR]
hf make api NAME [DIR]
hf make rpc NAME [DIR]
hf make job NAME [DIR]
hf make consumer NAME [DIR]
hf make command NAME [DIR]
hf make model NAME TABLE KEY:TYPE,COLUMN:TYPE,... [DIR]
hf make model --from-db NAME TABLE [--bool=COLUMN,...] [DIR]
hf make migration VERSION TABLE KEY:TYPE,COLUMN:TYPE,... [DIR]
hf make migration --from-db VERSION TABLE [DIR]
hf generate [DIR] | hf check [DIR] | hf inspect [DIR] | hf doctor [DIR]
hf weave [PACKAGE] | hf weave-check [PACKAGE]
hf watch DIR -- COMMAND [ARG...]
` + updateUsage + `
hf version`

func run(args []string) error {
	// A DSN supplied for introspection must never propagate to Go, project
	// commands, or the application launched by watch. The probe uses stdin.
	dsn, provided := os.LookupEnv(schemaDSN)
	if provided {
		if err := os.Unsetenv(schemaDSN); err != nil {
			return err
		}
		defer os.Setenv(schemaDSN, dsn)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "version", "--version":
		if len(args) != 1 {
			return errors.New(usage)
		}
		fmt.Println(versionString())
		return nil
	case "update":
		return update(args[1:])
	case "build":
		return buildProject(args[1:])
	case "new":
		return newProject(args[1:])
	case "component":
		return component(args[1:])
	case "explain":
		return explain(args[1:])
	case "make":
		if len(args) > 2 && args[1] == "migration" && args[2] == "--from-db" {
			return migrationFromMySQL(args[3:], dsn)
		}
		if len(args) > 2 && args[1] == "model" && args[2] == "--from-db" {
			return fromMySQL(args[3:], dsn)
		}
		if len(args) > 1 && (args[1] == "model" || args[1] == "migration") {
			return makeSchema(args[1:])
		}
		return makeModule(args[1:])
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
	if len(args) > 2 {
		return errors.New(usage)
	}
	check := false
	switch args[0] {
	case "generate":
	case "check", "inspect", "doctor":
		check = true
	case "weave", "weave-check":
		return weaving.Generate(dir, args[0] == "weave-check")
	default:
		return errors.New(usage)
	}
	dir = appRoot(dir)
	if args[0] == "doctor" {
		return doctor(dir)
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
