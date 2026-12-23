// Command hfdiff compares two offline captures for migration review.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const version = "0.1.0-alpha.1"
const help = `hfdiff - compare two local JSON arrays (no network)
  hfdiff http [--paths] SOURCE TARGET
  hfdiff rows --key field[,field...] [--paths] SOURCE TARGET
  hfdiff drain --key field[,field...] [--paths] SOURCE TARGET
Exit 0 equal or drained; 1 differences; 2 invalid or incomparable.
Report uses 1-based source/target rows and at most 100 details.
--paths prints JSON field names. Do not use for untrusted or sensitive fields.
See README.md for record formats and limits.`

func execute(args []string, w io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "version", "--version":
			fmt.Fprintln(w, version)
			return 0
		case "help", "--help", "-h":
			fmt.Fprintln(w, help)
			return 0
		}
	}
	out := &result{Items: []issue{}}
	done := func(status int) int {
		out.Outcome = []string{"pass", "different", "invalid"}[status]
		if json.NewEncoder(w).Encode(out) != nil {
			return 2
		}
		return status
	}
	fail := func(code string) int { out.add(code, 0, 0, ""); return done(2) }
	if len(args) < 3 {
		return fail("usage")
	}
	switch args[0] {
	case "http", "rows", "drain":
		out.Mode = args[0]
	default:
		return fail("usage")
	}
	opts := flag.NewFlagSet("hfdiff", flag.ContinueOnError)
	opts.SetOutput(io.Discard)
	key := ""
	if out.Mode != "http" {
		opts.Func("key", "key fields", func(s string) error {
			if key != "" || s == "" {
				return errors.New("expected one key option")
			}
			key = s
			return nil
		})
	}
	opts.BoolVar(&out.paths, "paths", false, "show paths")
	if opts.Parse(args[1:]) != nil || opts.NArg() != 2 {
		return fail("usage")
	}
	keys := []string{"case"}
	if out.Mode != "http" {
		keys = strings.Split(key, ",")
		seen := map[string]bool{}
		if len(keys) > 16 {
			return fail("key_flag")
		}
		for _, k := range keys {
			if k == "" || strings.TrimSpace(k) != k || seen[k] ||
				(out.Mode == "drain" && (k == "done" || k == "attempts" || k == "receipts")) {
				return fail("key_flag")
			}
			seen[k] = true
		}
	}
	left, e := readArray(opts.Arg(0))
	if e != nil {
		return fail("source_input")
	}
	right, e := readArray(opts.Arg(1))
	if e != nil {
		return fail("target_input")
	}
	return done(out.compare(left, right, keys))
}
func main() { os.Exit(execute(os.Args[1:], os.Stdout)) }
