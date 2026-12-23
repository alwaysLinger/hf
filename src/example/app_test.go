package example

import (
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestConcurrentLifecycle(t *testing.T) {
	var mu sync.Mutex
	done := map[string]bool{}
	app, closeApp, err := New(func(v Trace) error {
		mu.Lock()
		defer mu.Unlock()
		if done[v.ID] || len(v.Steps) != 12 || v.Steps[0] != "received" || v.Steps[11] != "terminated/200/ok" {
			t.Errorf("trace %+v", v)
		}
		done[v.ID] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp()
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			id := fmt.Sprint(i)
			r := httptest.NewRequest("GET", "/hello/x", nil)
			r.Header.Set("X-Id", id)
			r.Header.Set("X-Mode", "yield")
			w := httptest.NewRecorder()
			app.ServeHTTP(w, r)
			if w.Body.String() != "Hi x/"+id+"|checked|audited" || w.Header().Get("X-Id") != id {
				t.Error("context", id, w.Body.String())
			}
		})
	}
	wg.Wait()
	if len(done) != 64 {
		t.Error("missing traces")
	}
}
