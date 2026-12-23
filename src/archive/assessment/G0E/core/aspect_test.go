package core

import (
	"errors"
	"strings"
	"testing"
)

// Only the proxy is decorated. A method invoked via the underlying receiver bypasses the proxy.
type target struct {
	log      *[]string
	abort    error
	dispatch func(bool) error
}

func (t *target) step(fail bool) error {
	*t.log = append(*t.log, "body")
	if fail {
		return t.abort
	}
	return nil
}
func (t *target) outer(fail bool) error {
	*t.log = append(*t.log, "outer")
	if t.dispatch != nil {
		return t.dispatch(fail)
	}
	return t.step(fail)
}

type wrapped struct{ *target }

func (w wrapped) step(fail bool) error {
	*w.log = append(*w.log, "before:step")
	defer func() { *w.log = append(*w.log, "finally") }()
	if err := w.target.step(fail); err != nil {
		*w.log = append(*w.log, "catch:abort")
		return err
	}
	*w.log = append(*w.log, "after:ok")
	return nil
}
func TestStepParity(t *testing.T) {
	for _, mode := range []string{"plain", "wrapper", "injected"} {
		for _, path := range []string{"step", "outer"} {
			for _, outcome := range []string{"ok", "abort"} {
				t.Run(mode+"/"+path+"/"+outcome, func(t *testing.T) {
					var log []string
					sentinel := errors.New("abort")
					x := &target{log: &log, abort: sentinel}
					w := wrapped{x}
					if mode == "injected" {
						x.dispatch = w.step
					}
					fn := w.step
					if mode == "plain" {
						fn = x.step
					}
					if path == "outer" {
						fn = w.outer
					}
					fail := outcome == "abort"
					err := fn(fail)
					if (fail && err != sentinel) || (!fail && err != nil) {
						t.Fatal(err)
					}
					expected := "body"
					if mode == "injected" || mode == "wrapper" && path == "step" {
						next := "after:ok"
						if fail {
							next = "catch:abort"
						}
						expected = "before:step body " + next + " finally"
					}
					if path == "outer" {
						expected = "outer " + expected
					}
					got := strings.Join(log, " ")
					t.Log(got)
					if got != expected {
						t.Fatal(expected)
					}
				})
			}
		}
	}
}
