package main

import (
	"github.com/huangdijia/hyperf-go/kernel"
	"github.com/huangdijia/hyperf-go/wired"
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
