package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	bundle "github.com/huangdijia/hyperf-go"
	"github.com/huangdijia/hyperf-go/internal/compiler"
	"github.com/huangdijia/hyperf-go/weaving"
)

const usage = "hf new DIR [MODULE] | hf generate [DIR] | hf check [DIR] | hf inspect [DIR] | hf weave [PACKAGE] | hf weave-check [PACKAGE]"

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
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
