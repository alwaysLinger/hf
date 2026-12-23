// Command hfgen builds a local constructor graph and typed service decorator.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const output = "zz_generated.go"

type options struct {
	dir, exclude, input, target, factory string
	strict                               bool
}

func main() {
	opt := options{}
	flag.StringVar(&opt.dir, "dir", ".", "package directory")
	flag.StringVar(&opt.exclude, "exclude", "", "comma-separated source basenames excluded from all checks")
	flag.StringVar(&opt.input, "input", "*Store", "one external dependency")
	flag.StringVar(&opt.target, "target", "Service", "local service interface")
	flag.StringVar(&opt.factory, "factory", "Generated", "generated factory name")
	flag.BoolVar(&opt.strict, "strict", false, "reject raw service receiver values outside field or method selectors")
	check := flag.Bool("check", false, "fail if output is missing or stale; do not write files")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(opt, *check); err != nil {
		fmt.Fprintln(os.Stderr, "hfgen:", err)
		os.Exit(1)
	}
}

func run(opt options, check bool) error {
	data, err := generate(opt)
	if err != nil {
		return err
	}
	return syncFile(filepath.Join(opt.dir, output), data, check)
}
