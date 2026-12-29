package di

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

type a struct{ b *b }
type b struct{ n int }

func makeA(c *Container) (*a, error) { v, e := Get[*b](c); return &a{v}, e }
func addA(r *Registry) error         { return Provide(r, makeA) }
func addB(r *Registry) error         { return Provide(r, func(*Container) (*b, error) { return &b{7}, nil }) }
func TestBindings(t *testing.T) {
	c, err := Build(addA, addB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	one, _ := Get[*a](c)
	if one == nil || one.b.n != 7 {
		t.Fatal("constructor")
	}
	for range 100 {
		t.Run("get", func(t *testing.T) {
			t.Parallel()
			two, e := Get[*a](c)
			fresh, f := Make[*a](c)
			if e != nil || f != nil || one != two || fresh == one || fresh.b != one.b {
				t.Error("scope")
			}
		})
	}
}
func TestFailedAssembly(t *testing.T) {
	bad := func(r *Registry) error {
		return Provide(r, func(c *Container) (*b, error) { _, err := Get[*a](c); return nil, err })
	}
	empty := func(r *Registry) error { return Provide(r, func(c *Container) (*b, error) { return nil, nil }) }
	for want, providers := range map[string][]Provider{"cycle": {addA, bad}, "no provider": {addA}, "duplicate": {addB, addB}, "nil service": {empty}} {
		if _, err := Build(providers...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
}
func TestStartupRollbackAndClose(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var log string
		stop, release := errors.New("start"), errors.New("close")
		c, err := Build(func(r *Registry) error {
			return Provide(r, func(c *Container) (*b, error) {
				if err := c.Own(func() error { log += "1"; return release }); err != nil {
					return nil, err
				}
				if err := c.Own(func() error { log += "2"; return nil }); err != nil {
					return nil, err
				}
				if fail {
					return nil, stop
				}
				return &b{}, nil
			})
		})
		if fail {
			if !errors.Is(err, stop) || !errors.Is(err, release) || c != nil {
				t.Fatal(err)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					if !errors.Is(c.Close(), release) {
						t.Error("cleanup error")
					}
				})
			}
			wg.Wait()
		}
		if log != "21" {
			t.Error(log)
		}
	}
}

func TestRollbackCannotRegisterAgain(t *testing.T) {
	for _, panics := range []bool{false, true} {
		ran := false
		func() {
			defer func() {
				if got := recover(); (got == "start") != panics || (!panics && got != nil) {
					t.Fatalf("panic %v", got)
				}
			}()
			_, err := Build(func(r *Registry) error {
				return Provide(r, func(c *Container) (*a, error) {
					_ = c.Own(func() error {
						ran = true
						if c.Own(func() error { return nil }) == nil {
							t.Error("accepted during cleanup")
						}
						return nil
					})
					_ = c.Own(func() error { panic("cleanup") })
					if panics {
						panic("start")
					}
					return nil, errors.New("start")
				})
			})
			if err == nil || !strings.Contains(err.Error(), "cleanup panic") {
				t.Error(err)
			}
		}()
		if !ran {
			t.Fatal("cleanup skipped")
		}
	}
}
