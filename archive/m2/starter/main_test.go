package main

import (
	"context"
	"example.org/hyperf-go/di"
	"example.org/orders/modules/store"
	"example.org/orders/wired"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestSameAssembly(t *testing.T) {
	app, err := wired.Build()
	if err != nil {
		t.Fatal(err)
	}
	state, err := di.Get[*store.State](app.Container)
	if err != nil {
		t.Fatal(err)
	}
	if state.Booted.Load() != 1 || state.Opens.Load() != 0 {
		t.Fatal("boot or eager initialization")
	}
	bad := httptest.NewRecorder()
	app.HTTP.ServeHTTP(bad, httptest.NewRequest("GET", "/orders/0", nil))
	if bad.Code != 422 || state.Opens.Load() != 0 {
		t.Fatal("denied calls initialized resource")
	}
	var wg sync.WaitGroup
	for n := 1; n <= 64; n++ {
		wg.Go(func() {
			id := fmt.Sprint(n)
			result, e := app.Call(context.Background(), "order", id)
			w := httptest.NewRecorder()
			app.HTTP.ServeHTTP(w, httptest.NewRequest("GET", "/orders/"+id, nil))
			want := fmt.Sprintf(`{"id":"%s","label":"order-cn-%s","steps":["policy.before","log.before","body","audit","state","receipt","log.after","policy.after"]}`, id, id)
			if e != nil || result != want || w.Code != 200 || w.Body.String() != want {
				t.Errorf("order %d %q %d %v", n, result, w.Code, e)
			}
		})
	}
	wg.Wait()
	if err = app.Close(); err != nil {
		t.Fatal(err)
	}
	if state.Opens.Load() != 1 || state.Closes.Load() != 1 {
		t.Fatal("resource ownership")
	}
}
