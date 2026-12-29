// Package hftest exercises an HF application in memory through its HTTP and
// command entry points.
package hftest

import (
	"context"
	"testing"

	"github.com/hyperf/hf/kernel"
)

// Client shares one application for the lifetime of the test. Finish any
// concurrent requests and commands before returning from the test.
type Client struct {
	app *kernel.App
}

// New calls build (typically wired.Build) once and registers the application's
// Close with t.Cleanup. The builder owns rollback on failure. Build and close
// errors fail the test without printing potentially sensitive details.
func New(t testing.TB, build func() (*kernel.App, error)) *Client {
	t.Helper()
	if build == nil {
		t.Fatal("hftest: nil builder")
	}
	app, err := build()
	if err != nil {
		t.Fatal("hftest: application build failed")
	}
	if app == nil {
		t.Fatal("hftest: builder returned a nil application")
	}
	t.Cleanup(func() {
		t.Helper()
		if err := app.Close(); err != nil {
			t.Error("hftest: application close failed")
		}
	})
	return &Client{app: app}
}

// App borrows the assembled application. The test cleanup owns its close.
func (c *Client) App() *kernel.App { return c.app }

// Call invokes the full registered command name and passes arguments verbatim.
func (c *Client) Call(ctx context.Context, name string, args ...string) (string, error) {
	return c.app.Call(ctx, name, args...)
}
