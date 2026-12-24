package database

import (
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolRouting(t *testing.T) {
	writer, a, b := new(sql.DB), new(sql.DB), new(sql.DB)
	if _, err := NewRouter(nil); err == nil {
		t.Fatal("nil writer")
	}
	if _, err := NewRouter(writer, nil); err == nil {
		t.Fatal("nil reader")
	}
	if err := ConfigurePool(writer, PoolOptions{MaxOpen: 4, MaxIdle: 5}); err == nil || writer.Stats().MaxOpenConnections != 0 {
		t.Fatal("bad bounds")
	}
	if err := ConfigurePool(writer, PoolOptions{MaxOpen: 4, MaxIdle: 1, IdleTimeout: time.Minute}); err != nil || writer.Stats().MaxOpenConnections != 4 {
		t.Fatal("pool limits", err)
	}
	only, err := NewRouter(writer)
	if err != nil || only.Session().Reader() != writer {
		t.Fatal("no replica", err)
	}
	readers := []*sql.DB{a, b}
	r, err := NewRouter(writer, readers...)
	if err != nil {
		t.Fatal(err)
	}
	readers[0] = writer
	var counts [2]atomic.Int64
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			s := r.Session()
			first := s.Reader()
			if s.Primary() != writer || s.Reader() != first || s.BypassCache() {
				t.Error("unstable session")
			}
			switch first {
			case a:
				counts[0].Add(1)
			case b:
				counts[1].Add(1)
			default:
				t.Error("invalid pool")
			}
		})
	}
	wg.Wait()
	if counts[0].Load() != 32 || counts[1].Load() != 32 {
		t.Fatal("unbalanced")
	}
}
