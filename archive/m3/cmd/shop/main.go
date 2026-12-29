package main

import (
	"example.org/hyperf-go/kernel"
	"example.org/hyperf-go/wired"
	"fmt"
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
