package main

import (
	"example.org/hyperf-go/kernel"
	"example.org/orders/wired"
	"fmt"
	"os"
)

//go:generate hf generate .
func main() {
	app, err := wired.Build()
	if err == nil {
		err = kernel.Run(app, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
