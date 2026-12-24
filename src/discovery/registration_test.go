package discovery

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type tracker struct {
	fakeRegistry
	registered, withdrawn int
	reject                bool
}

func (s *tracker) Register(context.Context, Instance) error {
	if s.reject {
		return ErrInvalid
	}
	s.registered++
	return nil
}

func (s *tracker) Deregister(ctx context.Context, v Instance) error {
	s.withdrawn++
	deadline, ok := ctx.Deadline()
	s.clean = ctx.Err() == nil && ok && time.Until(deadline) == 3*time.Second
	if s.broken {
		return ErrMissing
	}
	return nil
}

func TestRegistration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := new(tracker)
		reg, err := RegisterScoped(ctx, s, Instance{})
		require(t, err)
		if s.registered != 1 {
			t.Fatal("registration must finish before returning")
		}
		time.Sleep(6 * time.Second)
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if e := reg.Close(); e != nil {
					t.Error(e)
				}
			})
		}
		wg.Wait()
		cancel()
		<-reg.Done()
		if s.beats != 1 || s.withdrawn != 1 || !s.clean {
			t.Fatal("cleanup", s)
		}
		if _, e := RegisterScoped(ctx, s, Instance{}); !errors.Is(e, context.Canceled) || s.registered != 1 {
			t.Fatal("registered with canceled context", s, e)
		}
		rejected := &tracker{reject: true}
		if _, e := RegisterScoped(t.Context(), rejected, Instance{}); !errors.Is(e, ErrInvalid) || rejected.withdrawn != 0 {
			t.Fatal("unexpected withdrawal after rejected registration", rejected, e)
		}
		broken := new(tracker)
		broken.broken = true
		reg, err = RegisterScoped(t.Context(), broken, Instance{})
		require(t, err)
		<-reg.Done()
		for range 2 {
			if e := reg.Close(); !errors.Is(e, ErrResponse) || !errors.Is(e, ErrMissing) {
				t.Fatal("heartbeat and withdrawal errors lost", e)
			}
		}
		if broken.withdrawn != 1 || !broken.clean {
			t.Fatal(broken)
		}
		t.Log("registration synchronous, 16 concurrent closers withdrew once; heartbeat and cleanup failures preserved")
	})
}
