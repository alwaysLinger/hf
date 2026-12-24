package acceptance_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/web"
)

// A shared Done channel wakes all waiters, including later subscribers.
// A single waiter's timeout must not close the shared coordinator.
func TestM19NativeCoordination(t *testing.T) {
	parent, stop := context.WithCancel(t.Context())
	defer stop()
	wait := func(ctx context.Context) error {
		select {
		case <-parent.Done():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	if !errors.Is(wait(expired), context.DeadlineExceeded) || parent.Err() != nil {
		t.Fatal("local timeout")
	}
	var group sync.WaitGroup
	ready := make(chan struct{}, 8)
	finished := make(chan struct{}, 8)
	for range cap(ready) {
		group.Go(func() {
			defer func() { finished <- struct{}{} }()
			ready <- struct{}{}
			if err := wait(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	for range cap(ready) {
		<-ready
	}
	stop()
	group.Wait()
	if len(finished) != cap(ready) || wait(t.Context()) != nil {
		t.Fatal("wake all, defer or late subscription")
	}
}

// Use a request-local query value, an explicit branch and an observing
// callback without implicit receiver mutation or PHP globals.
func TestM19NativeRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value, ok := web.Inputs(r).Query("name")
		if !ok {
			http.Error(w, "missing", 400)
			return
		}
		name := value.(string)
		if r.Header.Get("X-Trim") == "yes" {
			name = strings.TrimSpace(name)
		}
		observe := func(s string) { w.Header().Set("X-Observed", s) }
		observe(name)
		_, _ = w.Write([]byte(name))
	})
	for _, tc := range []struct {
		query, trim, want string
		code              int
	}{{"?name=+go+", "yes", "go", 200}, {"?name=+go+", "", " go ", 200}, {"", "", "missing\n", 400}} {
		r := httptest.NewRequest("GET", "/"+tc.query, nil)
		r.Header.Set("X-Trim", tc.trim)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.code || w.Body.String() != tc.want || (tc.code == 200 && w.Header().Get("X-Observed") != tc.want) {
			t.Fatal(tc, w)
		}
	}
}

// Verify that Go tooling can resolve a public method without PHP stub files.
func TestM19NativeTypes(t *testing.T) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "catalog.go", "package catalog; type Order struct{ ID int };func(o Order) Key() int{return o.ID}", 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("example.org/catalog", fs, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	method := types.NewMethodSet(pkg.Scope().Lookup("Order").Type()).Lookup(pkg, "Key")
	if method == nil || method.Type().String() != "func() int" {
		t.Fatal(method)
	}
}
