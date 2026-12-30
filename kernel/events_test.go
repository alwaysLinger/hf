package kernel_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hf/config"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/kernel"
)

type payment struct{ calls string }

const paymentName = "github.com/hyperf/hf/kernel_test.payment"

func TestEventAssembly(t *testing.T) {
	runtimeEnv(t)
	ctx := t.Context()
	bus, err := event.NewNamed(map[string][]string{paymentName: {"order"}, "refund": {"order"}})
	if err != nil {
		t.Fatal(err)
	}
	type sender struct{ bus *event.NamedDispatcher }
	service := func(r *di.Registry) error {
		return di.Provide(r, func(c *di.Container) (*sender, error) {
			d, err := di.Get[*event.NamedDispatcher](c)
			if err != nil {
				return nil, err
			}
			if err := kernel.Publish(ctx, d, &payment{}); err == nil || !strings.Contains(err.Error(), paymentName) {
				t.Errorf("constructor publish: %v", err)
			}
			return &sender{d}, nil // The constructor elects to defer publishing.
		})
	}
	mark := func(label string) event.Listener {
		return func(_ context.Context, v any) error {
			v.(*payment).calls += label
			return nil
		}
	}
	var boot, start payment
	app, err := kernel.Build(config.New(nil), bus, []di.Provider{service}, func(a *kernel.App) error {
		s, err := di.Get[*sender](a.Container)
		if err != nil {
			return err
		}
		if err := a.Bus.On("order", 0, mark("A")); err != nil {
			return err
		}
		if err := s.bus.Dispatch(ctx, "refund", &payment{}); err == nil {
			t.Error("dispatch during partial binding succeeded")
		}
		for _, name := range []string{paymentName, "refund"} {
			if err := a.Bus.On(name, 1, mark("C")); err != nil {
				return err
			}
		}
		if err := a.Bus.On(kernel.Boot, 0, func(ctx context.Context, _ any) error {
			return kernel.Publish(ctx, s.bus, &boot)
		}); err != nil {
			return err
		}
		a.Commands["send"] = func(ctx context.Context, args []string) (string, error) {
			var p payment
			err := s.bus.Dispatch(ctx, args[0], &p)
			return p.calls, err
		}
		return a.Lifecycle.Append(kernel.Hook{Name: "sender", Start: func(ctx context.Context) error {
			return kernel.Publish(ctx, s.bus, &start)
		}})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if boot.calls != "CA" || start.calls != "CA" {
		t.Errorf("boot=%q start=%q", boot.calls, start.calls)
	}
	for name, want := range map[string]string{paymentName: "CA", "order": "A"} {
		if got, err := app.Call(ctx, "send", name); err != nil || got != want {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	// The other concrete event sharing this alias has no snapshot yet.
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if got, err := app.Call(ctx, "send", "refund"); err != nil || got != "CA" {
				t.Errorf("refund: got %q, %v", got, err)
			}
		})
	}
	wg.Wait()
}

func TestConstructorPublishFailsStartup(t *testing.T) {
	runtimeEnv(t)
	bus := new(event.NamedDispatcher)
	released := 0
	service := func(r *di.Registry) error {
		return di.ProvideResource(r, func(c *di.Container) (*payment, func() error, error) {
			d, err := di.Get[*event.NamedDispatcher](c)
			if err != nil {
				return nil, nil, err
			}
			p := new(payment)
			return p, func() error { released++; return nil }, kernel.Publish(t.Context(), d, p)
		})
	}
	app, err := kernel.Build(config.New(nil), bus, []di.Provider{service}, func(*kernel.App) error {
		t.Error("binding reached after constructor failure")
		return nil
	})
	if app != nil {
		app.Close()
		t.Fatal("startup succeeded despite premature publish")
	}
	if err == nil || !strings.Contains(err.Error(), paymentName) || released != 1 {
		t.Fatalf("startup error=%v released=%d", err, released)
	}
	if err := bus.Dispatch(t.Context(), "other", nil); err != nil {
		t.Fatal("dispatch still blocked after failed startup", err)
	}
}
