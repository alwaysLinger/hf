package logger

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func TestChannels(t *testing.T) {
	var b bytes.Buffer
	var level slog.LevelVar
	opts := []string{"token", "credentials"}
	f, err := New(map[string]Channel{"main": {Writer: &b, Level: &level, Redact: opts}, "audit": {Writer: &b}})
	if err != nil {
		t.Fatal(err)
	}
	opts[0] = "other"
	if _, err = f.Get("shop", "missing"); err == nil {
		t.Fatal("unknown channel")
	}
	l, err := f.Get("shop", "main")
	if err != nil {
		t.Fatal(err)
	}
	l.Debug("skip")
	level.Set(slog.LevelDebug)
	l.With("Token", "raw1").Debug("ok", slog.Group("credentials", "nested", "raw2"), slog.Group("fields", "TOKEN", "raw3"))
	if strings.Contains(b.String(), "raw") || strings.Contains(b.String(), "skip") || strings.Count(b.String(), "[redacted]") != 3 {
		t.Fatal(b.String())
	}
	b.Reset()
	var wg sync.WaitGroup
	for i := range 80 {
		wg.Go(func() {
			channel := []string{"main", "audit"}[i%2]
			child, e := f.Get("shop", channel)
			if e != nil || (child == l) != (channel == "main") {
				t.Error("logger identity")
				return
			}
			child.With("request", i).Info("read")
		})
	}
	wg.Wait()
	seen := map[int]bool{}
	for line := range strings.Lines(b.String()) {
		var v struct {
			Request       int
			Name, Channel string
		}
		if json.Unmarshal([]byte(line), &v) != nil || v.Name != "shop" || v.Channel != []string{"main", "audit"}[v.Request%2] {
			t.Fatal(line)
		}
		seen[v.Request] = true
	}
	if len(seen) != 80 {
		t.Fatal("records lost")
	}
}
