package main

import (
	"fmt"
	"github.com/hyperf/hf/src/kernel"
	"github.com/hyperf/hf/src/wired"
	"os"
)

func main() {
	app, e := wired.Build()
	if e == nil {
		e = kernel.Run(app, os.Args[1:])
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
