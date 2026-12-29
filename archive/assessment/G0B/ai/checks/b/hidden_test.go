package feature

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestAI(t *testing.T) {
	for _, k := range []string{"ok", "unchanged", "fatal", "busy", "wrapped", "exhausted", "canceled", "cancelBetween", "secondError", "parallel"} {
		t.Run(k, func(t *testing.T) {
			type key struct{}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, k))
			defer cancel()
			var mu sync.Mutex
			attempts := map[string]int{}
			fatal := errors.New("fatal")
			wrapped := fmt.Errorf("wrap: %w", ErrBusy)
			store := WithRetry(StoreFunc(func(c context.Context, op, id string) (bool, error) {
				mu.Lock()
				defer mu.Unlock()
				if c != ctx || op != "submit" {
					t.Error("context/operation")
				}
				attempts[id]++
				if k == "cancelBetween" {
					cancel()
					return false, ErrBusy
				}
				if k == "fatal" || k == "secondError" && attempts[id] > 1 {
					return false, fatal
				}
				if k == "exhausted" || k == "wrapped" && attempts[id] == 1 {
					return false, wrapped
				}
				if (k == "busy" || k == "parallel" || k == "secondError") && attempts[id] == 1 {
					return false, ErrBusy
				}
				return k != "unchanged", nil
			}))
			want := 1
			ok := true
			var e error
			switch k {
			case "unchanged":
				ok = false
			case "fatal":
				ok = false
				e = fatal
			case "busy", "wrapped", "parallel":
				want = 2
			case "secondError":
				want = 2
				ok = false
				e = fatal
			case "exhausted":
				want = 2
				ok = false
				e = wrapped
			case "canceled":
				cancel()
				want = 0
				ok = false
				e = context.Canceled
			case "cancelBetween":
				ok = false
				e = context.Canceled
			}
			var wg sync.WaitGroup
			n := 1
			if k == "parallel" {
				n = 32
			}
			for j := 0; j < n; j++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					id := fmt.Sprint(j)
					v, err := store.Save(ctx, "submit", id)
					mu.Lock()
					defer mu.Unlock()
					if attempts[id] != want || v != ok || err != e {
						t.Errorf("attempts %d changed %v error %v", attempts[id], v, err)
					}
				}()
			}
			wg.Wait()
		})
	}
}
