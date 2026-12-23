package kernel

import (
	"context"
	"errors"
	"github.com/huangdijia/hyperf-go/src/config"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/web"
	"testing"
)

type res struct{ v int }

func TestFailureRelease(t *testing.T) {
	sentinel := errors.New("boot broke")
	for _, stage := range []string{"bind", "boot", "route", "config", "panic", "normal"} {
		count := 0
		d, _ := event.NewNamed(nil)
		cfg := config.New(nil)
		service := func(r *di.Registry) error {
			return di.Provide(r, func(c *di.Container) (*res, error) { return &res{3}, c.Own(func() error { count++; return nil }) })
		}
		func() {
			defer func() {
				got := recover()
				if stage == "panic" && got != sentinel || stage != "panic" && got != nil {
					t.Fatal(stage, got)
				}
			}()
			a, e := Build(cfg, d, []di.Provider{service}, func(a *App) error {
				switch stage {
				case "bind":
					return sentinel
				case "boot":
					return d.On(Boot, 0, func(context.Context, any) error { return sentinel })
				case "route":
					a.Routes = append(a.Routes, web.Route{})
				case "config":
					cfg.Set("http.max_json_bytes", 0)
				case "panic":
					panic(sentinel)
				}
				return nil
			})
			if stage == "normal" {
				if e != nil || count != 0 {
					t.Fatal(e)
				}
				if _, err := a.Call(context.Background(), "unknown"); err == nil {
					t.Fatal("unknown accepted")
				}
				if err := a.Close(); err != nil {
					t.Error(err)
				}
			} else if e == nil || a != nil {
				t.Fatal(stage, e)
			}
		}()
		if count != 1 {
			t.Fatal("release", stage, count)
		}
	}
}
func TestCommandPanicReleases(t *testing.T) {
	count := 0
	crash := errors.New("command panic")
	bus, _ := event.NewNamed(nil)
	app, err := Build(config.New(nil), bus, []di.Provider{
		func(r *di.Registry) error {
			return di.Provide(r, func(c *di.Container) (*res, error) {
				return &res{}, c.Own(func() error { count++; return nil })
			})
		},
	}, func(a *App) error {
		a.Commands["panic"] = func(context.Context, []string) (string, error) { panic(crash) }
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p := recover(); p != crash || count != 1 {
			t.Fatalf("%v close %d", p, count)
		}
	}()
	_ = Run(app, []string{"panic"})
}
