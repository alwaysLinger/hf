package configcenter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupJSONHTTP(t *testing.T) {
	for _, backend := range []string{"Nacos", "Apollo"} {
		t.Run(backend, func(t *testing.T) {
			// Each attempt reads both parts. The left value changes even
			// when the right request fails or the application rejects it.
			rows := [][2]string{
				{"100", "50"}, {"200", "50"}, {"300", "304"}, {"400", "404"},
				{"500", "stall"}, {"600", "reject"}, {"700", "70"}, {"700", "70"},
			}
			names := [2]string{"application", "previous"}
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(hits.Add(1)) - 1
				row, part := i/2, i%2
				name := names[part]
				path := "/nacos/v1/cs/configs"
				query := url.Values{"dataId": {name + ".json"}, "group": {"orders/" + name}, "tenant": {"tenant+" + name}}
				if backend == "Apollo" {
					path = "/configs/shop/default/ns-" + name
					query = url.Values{"ip": {"127.0.0.1"}}
				}
				if row >= len(rows) || r.Method != http.MethodGet || r.URL.Path != path || r.URL.Query().Encode() != query.Encode() {
					t.Errorf("unexpected request %d: %s %s", i, r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				value := rows[row][part]
				switch value {
				case "304":
					w.WriteHeader(http.StatusNotModified)
				case "404":
					w.WriteHeader(http.StatusNotFound)
				case "stall":
					<-r.Context().Done()
				default:
					body := fmt.Sprintf(`{"timeout":%q}`, value)
					if backend == "Apollo" {
						body = fmt.Sprintf(`{"releaseKey":"%s-%s","configurations":%s}`, name, value, body)
					}
					fmt.Fprint(w, body)
				}
			}))
			defer srv.Close()
			var parts []JSONPart
			// Register in reverse order. The application aliases need not
			// match the backend's Data IDs or namespaces.
			for _, name := range slices.Backward(names[:]) {
				var src Source = Nacos{URL: srv.URL, DataID: name + ".json", Group: "orders/" + name, Tenant: "tenant+" + name, Client: srv.Client()}
				if backend == "Apollo" {
					src = Apollo{URL: srv.URL, AppID: "shop", Cluster: "default", Namespace: "ns-" + name, IP: "127.0.0.1", Client: srv.Client()}
				}
				parts = append(parts, JSONPart{Name: name, Source: src})
			}
			src, err := GroupJSON(parts...)
			if err != nil {
				t.Fatal(err)
			}
			body := func(row int) string {
				return fmt.Sprintf(`{"application":{"timeout":%q},"previous":{"timeout":%q}}`, rows[row][0], rows[row][1])
			}
			rejected := errors.New("policy rejected")
			var applied []string
			c, err := NewWithHistory(src, func(_ context.Context, s Snapshot) error {
				if string(s.Data) == body(5) {
					return rejected
				}
				applied = append(applied, string(s.Data))
				return nil
			}, 3)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			for range 2 {
				if changed, err := c.Refresh(ctx); !changed || err != nil {
					t.Fatal(changed, err)
				}
			}
			versions := c.Versions()
			if len(versions) != 2 {
				t.Fatal("missing accepted versions", versions)
			}
			if err := c.Rollback(ctx, versions[0], versions[1]); err != nil {
				t.Fatal(err)
			}
			pinned := c.Versions()
			for _, want := range []error{ErrInvalid, ErrNotFound, context.DeadlineExceeded, rejected} {
				attempt := ctx
				if want == context.DeadlineExceeded {
					var cancel context.CancelFunc
					attempt, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
					defer cancel()
				}
				if err := c.Resume(attempt, pinned[0]); !errors.Is(err, want) {
					t.Fatalf("resume: got %v, want %v", err, want)
				}
				if s, ok := c.Current(); !ok || string(s.Data) != body(0) || !c.Pinned() || !slices.Equal(pinned, c.Versions()) || len(applied) != 3 {
					t.Fatal("failed resume changed pinned group", want)
				}
			}
			if err := c.Resume(ctx, pinned[0]); err != nil || c.Pinned() {
				t.Fatal("resume", err)
			}
			if changed, err := c.Refresh(ctx); changed || err != nil || int(hits.Load()) != 2*len(rows) {
				t.Fatal("unchanged refresh", changed, err, hits.Load())
			}
			if !slices.Equal(applied, []string{body(0), body(1), body(0), body(6)}) {
				t.Fatal("group crossed attempts", applied)
			}
		})
	}
}
