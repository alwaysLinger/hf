package main

import (
	"fmt"
	"github.com/hyperf/hyperf-go/src/kernel"
	"github.com/hyperf/hyperf-go/src/wired"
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
