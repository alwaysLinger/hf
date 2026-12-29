package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHFTestFakeConsumer(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GONOPROXY", "none")
	t.Setenv("GOMODCACHE", t.TempDir())
	root := filepath.Join(t.TempDir(), "shop")
	if err := run([]string{"new", "--preset", "minimal", root, "example.org/shop"}); err != nil {
		t.Fatal(err)
	}

	// Providers must be visible to the compiler. Keep them in this disposable
	// application only, alongside the handler and its generated listener.
	if err := os.WriteFile(filepath.Join(root, "modules", "app", "refund.go"), []byte(refundFakeModule), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "refund_test.go"), []byte(refundFakeProbe), 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"generate", "check"} {
		if err := run([]string{command, root}); err != nil {
			t.Fatal(command, err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-mod=readonly", "-race", "-count=1", "-v", "-run", "^TestFakeBindings$", ".")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestFakeBindings ")) || bytes.Contains(out, []byte("--- SKIP:")) {
		t.Fatalf("fake consumer: %v\n%s", err, out)
	}
}

const refundFakeModule = `package app

import (
	"context"
	"net/http"
	"strings"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/queue"
	"github.com/hyperf/hf/web"
)

const Endpoint = "https://payments.invalid/refunds"
const EventName = "example.org/shop/modules/app.Refunded"

//hyperf:provide
func Publisher() *fake.Publisher { return fake.NewPublisher() }

//hyperf:provide
func Transport() *fake.Transport { return fake.NewTransport() }

//hyperf:provide
func Client(tr http.RoundTripper) *http.Client { return &http.Client{Transport: tr} }

//hyperf:provide
func Events() (*fake.Events, error) { return fake.NewEvents(EventName) }

//hyperf:event
type Refunded struct{ ID string }

//hyperf:listen 10
func Notify(ctx context.Context, e *Refunded, seen *fake.Events, p queue.Publisher) error {
	if err := kernel.Publish(ctx, seen.Bus(), e); err != nil { return err }
	msg, err := queue.NewMessage(e.ID, "refund.notify", e)
	if err != nil { return err }
	return p.Publish(ctx, msg)
}

//hyperf:route POST /refund/{id}
func Refund(r *http.Request, client *http.Client, bus *event.NamedDispatcher) (web.Response, error) {
	id := r.PathValue("id")
	req, err := http.NewRequestWithContext(r.Context(), "POST", Endpoint, strings.NewReader(id))
	if err != nil { return web.Response{}, err }
	res, err := client.Do(req)
	if err != nil { return web.Response{}, &web.HTTPError{Status: 502} }
	defer res.Body.Close()
	if res.StatusCode != 204 { return web.Response{}, &web.HTTPError{Status: 502} }
	return web.Text(202, id), kernel.Publish(r.Context(), bus, &Refunded{ID: id})
}
`

const refundFakeProbe = `package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.org/shop/modules/app"
	"example.org/shop/wired"
	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/hftest"
	"github.com/hyperf/hf/hftest/fake"
)

func TestFakeBindings(t *testing.T) {
	t.Setenv("HF_ENV", "test")
	t.Setenv("HF_CONFIG_DIR", "config")
	for _, expected := range []bool{true, false} {
		c := hftest.New(t, wired.Build)
		tr, err := di.Get[*fake.Transport](c.App().Container)
		if err != nil { t.Fatal(err) }
		client, err := di.Get[*http.Client](c.App().Container)
		if err != nil || client.Transport != tr { t.Fatal("client is not bound to this application's transport", err) }
		p, err := di.Get[*fake.Publisher](c.App().Container)
		if err != nil { t.Fatal(err) }
		seen, err := di.Get[*fake.Events](c.App().Container)
		if err != nil || seen.Bus() == c.App().Bus { t.Fatal("expected a separate recording bus", err) }
		if expected {
			if err := tr.Expect("POST", app.Endpoint, fake.Reply{Status: 204}); err != nil { t.Fatal(err) }
		}
		r := c.Do(httptest.NewRequestWithContext(t.Context(), "POST", "/refund/42", nil))
		calls := tr.Calls()
		if len(calls) != 1 || calls[0].URL != app.Endpoint || string(calls[0].Body) != "42" {
			t.Fatal("outbound request did not reach this application's transport")
		}
		n, ok := seen.Count(app.EventName)
		if !ok { t.Fatal("missing event counter") }
		if expected {
			hftest.AssertStatus(t, r, 202)
			if err := tr.Verify(); err != nil { t.Fatal(err) }
			sent := p.Published()
			if n != 1 || len(p.Attempts()) != 1 || len(sent) != 1 || sent[0].ID != "42" || sent[0].Name != "refund.notify" {
				t.Fatal("expected one refund event and one notification")
			}
		} else {
			hftest.AssertStatus(t, r, 502)
			if !errors.Is(calls[0].Err, fake.ErrUnexpectedCall) || !errors.Is(tr.Verify(), fake.ErrUnexpectedCall) {
				t.Fatal("unconfigured request must be rejected and reported")
			}
			if n != 0 || len(p.Attempts()) != 0 { t.Fatal("unexpected refund event or notification") }
		}
	}
}
`
