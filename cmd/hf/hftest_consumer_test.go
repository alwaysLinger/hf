package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHFTestOfflineConsumers(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOMODCACHE", t.TempDir())
	for _, tc := range []struct{ preset, probe string }{
		{"orders", ordersHFTestProbe},
		{"minimal", minimalHFTestProbe},
	} {
		t.Run(tc.preset, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "shop")
			if err := run([]string{"new", "--preset", tc.preset, root, "example.org/shop"}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "consumer_test.go"), []byte(tc.probe), 0600); err != nil {
				t.Fatal(err)
			}
			deps, err := goOutput(root, "list", "-mod=readonly", "-deps", ".")
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(deps, []byte("github.com/hyperf/hf/hftest")) {
				t.Fatal("production entry point depends on hftest")
			}
			cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=readonly", "-race", "-count=1", "-v", ".")
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(out, []byte("--- PASS: TestHFTestConsumer ")) ||
				bytes.Contains(out, []byte("--- SKIP:")) {
				t.Fatalf("consumer test: %v\n%s", err, out)
			}
		})
	}
}

const ordersHFTestProbe = `package main

import (
	"errors"
	"strconv"
	"testing"

	"example.org/shop/modules/orders"
	"example.org/shop/modules/store"
	"example.org/shop/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/hftest"
	"github.com/hyperf/hf/hftest/factory"
)

func TestHFTestConsumer(t *testing.T) {
	t.Setenv("HF_ORDER_DIR", t.TempDir())
	c := hftest.New(t, wired.Build)
	state, err := di.Get[*store.State](c.App().Container)
	if err != nil { t.Fatal(err) }
	base := factory.New(func(id uint64) orders.Request {
		return orders.Request{ID: strconv.FormatUint(id, 10), Amount: "1.23"}
	})
	invalid := base.State(func(r *orders.Request) { r.Amount = "0.00" })
	bad, err := c.JSON(t.Context(), "POST", "/orders", invalid.Make(42))
	if err != nil { t.Fatal(err) }
	hftest.AssertFieldError(t, bad, "amount", "amount")
	if state.Opens.Load() != 0 { t.Fatal("invalid order initialized the receipt resource") }

	rows, err := base.MakeMany(42, 2)
	if err != nil || len(rows) != 2 || rows[0].ID != "42" || rows[1].ID != "43" {
		t.Fatal("unexpected order sequence", err)
	}
	for _, row := range rows {
		r, err := c.JSON(t.Context(), "POST", "/orders", row)
		if err != nil { t.Fatal(err) }
		hftest.AssertStatus(t, r, 201)
		got, err := c.Call(t.Context(), "receipt", row.ID)
		if err != nil || got != r.Body.String() || state.Opens.Load() != 1 {
			t.Fatal("HTTP and command did not share the newly created receipt", err)
		}
	}

	var other *store.State
	t.Run("isolated", func(t *testing.T) {
		t.Setenv("HF_ORDER_DIR", t.TempDir())
		second := hftest.New(t, wired.Build)
		var err error
		other, err = di.Get[*store.State](second.App().Container)
		if err != nil || other == state || other.Opens.Load() != 0 { t.Fatal("shared state", err) }
		if _, err := second.Call(t.Context(), "receipt", "42"); !errors.Is(err, orders.ErrMissing) {
			t.Fatal("second application inherited the receipt", err)
		}
		if _, err := second.Call(t.Context(), "order", "7"); err != nil { t.Fatal(err) }
	})
	// Only the nested test's cleanup has run.
	if other == nil || other.Opens.Load() != 1 || other.Closes.Load() != 1 || state.Closes.Load() != 0 {
		t.Fatal("cleanup did not release exactly the nested application's resource")
	}
}
`

const minimalHFTestProbe = `package main

import (
	"net/http/httptest"
	"testing"

	"example.org/shop/wired"
	"github.com/hyperf/hf/hftest"
)

func TestHFTestConsumer(t *testing.T) {
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	c := hftest.New(t, wired.Build)
	info, err := c.Call(t.Context(), "app info")
	if err != nil || info != "name=app-test env=test features=http" { t.Fatal("app info", err) }
	r := c.Do(httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
	hftest.AssertStatus(t, r, 200)
	home, err := hftest.DecodeJSON[map[string]string](r)
	if err != nil || home["message"] != "Hi, HF." { t.Fatal("home", err) }
}
`
