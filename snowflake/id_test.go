package snowflake

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestM19Snowflake(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const base = "../archive/m3/idcheck/"
	var cases []struct {
		Name string
		Meta
	}
	raw, err := os.ReadFile(base + "cases.json")
	if err != nil || json.Unmarshal(raw, &cases) != nil || len(cases) != 8 {
		t.Fatal("missing test vectors", err)
	}
	vectors := map[string]any{}
	for _, v := range cases {
		id, err := Encode(v.Meta)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Decode(id, v.Epoch)
		if err != nil || m != v.Meta {
			t.Fatalf("%s: %v %v", v.Name, m, err)
		}
		vectors[v.Name] = map[string]any{"id": id, "decoded": m}
	}
	now := EpochMS + 100
	var ticks []int64
	clock := func() int64 {
		if len(ticks) > 0 {
			now, ticks = ticks[0], ticks[1:]
		}
		return now
	}
	g, err := NewWithClock(EpochMS, 7, 19, clock)
	if err != nil {
		t.Fatal(err)
	}
	emit := func(seq int64) []any {
		t.Helper()
		wire, err := g.Next(ctx)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Decode(wire, EpochMS)
		if err != nil || m != (Meta{EpochMS, now, 7, 19, seq}) {
			t.Fatalf("seq=%d: %v %v", seq, m, err)
		}
		return []any{m.MS, m.Seq, wire}
	}
	tr := map[string]any{"initial_same": emit(1)}
	now++
	tr["new_ms"] = emit(0)
	for i := int64(1); i <= 4094; i++ {
		tr["last_auto"] = emit(i)
	}
	deadline, stop := context.WithTimeout(ctx, 3*time.Millisecond)
	defer stop()
	if _, err = g.Next(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("exhaustion", err)
	}
	ticks = []int64{now, now, now + 1}
	tr["rollover"] = emit(0)
	now = EpochMS + 100
	if _, err = g.Next(ctx); err != ErrBackward {
		t.Fatal("rollback", err)
	}
	tr["rollback"] = "rejected"
	now = EpochMS + 103
	tr["recovered"] = emit(0)
	now = EpochMS - 1
	if _, err = NewWithClock(EpochMS, 7, 19, clock); err != ErrRange {
		t.Fatal("epoch", err)
	}
	tr["pre_epoch"] = "rejected"
	t.Log("snowflake: 8 vectors, 7 transitions, exhaustion canceled")
	if os.Getenv("M19_PHP") != "1" {
		return
	}
	data, err := json.Marshal(map[string]any{"vectors": vectors, "transitions": tr, "layout": []int{41, 5, 5, 12}, "default_epoch": EpochMS})
	if err != nil {
		t.Fatal(err)
	}
	peer := filepath.Join(t.TempDir(), "ids.json")
	if err = os.WriteFile(peer, data, 0600); err != nil {
		t.Fatal(err)
	}
	php := filepath.Join(os.Getenv("HYPERF_PHP_HOME"), "bin/php")
	out, err := exec.CommandContext(ctx, php, "-d", "swoole.use_shortname=Off", base+"reference.php", peer).CombinedOutput()
	var want, got any
	if err != nil || json.Unmarshal(out, &want) != nil || json.Unmarshal(data, &got) != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("PHP: %v %s\nGo: %s", err, out, data)
	}
	t.Log("snowflake parity: 8 vectors, 7 transitions")
}

func TestM19ConcurrentIDs(t *testing.T) {
	g, err := NewWithClock(0, 1, 1, func() int64 { return 42 })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	ids := make(chan string, 2048)
	for range 32 {
		wg.Go(func() {
			for range 64 {
				id, err := g.Next(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				ids <- id
			}
		})
	}
	wg.Wait()
	close(ids)
	unique := map[string]bool{}
	for id := range ids {
		unique[id] = true
	}
	if len(unique) != cap(ids) {
		t.Fatal("duplicate or missing IDs", len(unique))
	}
	cancel()
	if _, err := g.Next(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestM19IDRange(t *testing.T) {
	for _, m := range []Meta{{Epoch: -1}, {DC: 32}, {Worker: -1}, {Seq: 4096}, {MS: 1 << 41}} {
		if _, err := Encode(m); err != ErrRange {
			t.Fatal(m)
		}
	}
	for _, s := range []string{"", "-1", "01", "+0", "9223372036854775808", "4194304"} {
		if _, err := Decode(s, math.MaxInt64); err != ErrRange {
			t.Fatal(s)
		}
	}
	if _, err := New(32, 0); err != ErrRange {
		t.Fatal(err)
	}
	if _, err := NewWithClock(0, 0, 0, nil); err != ErrRange {
		t.Fatal(err)
	}
}
