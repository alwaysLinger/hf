// Command hgc creates manual and generated Go application packages.
package main

import (
	"errors"
	"fmt"
	"os"

	"example.org/hgc/scaffold"
)

const usage = "usage: hgc new DIR manual|kit\n       hgc gen DIR\n       hgc check DIR"

func run(args []string) error {
	switch {
	case len(args) == 3 && args[0] == "new":
		return scaffold.New(args[1], args[2])
	case len(args) == 2 && args[0] == "gen":
		return scaffold.Gen(args[1])
	case len(args) == 2 && args[0] == "check":
		return scaffold.Check(args[1])
	default:
		return errors.New(usage)
	}
}

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help") {
		fmt.Println(usage)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "hgc:", err)
		os.Exit(1)
	}
}
