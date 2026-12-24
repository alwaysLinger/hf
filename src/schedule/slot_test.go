package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/queue"
	"github.com/redis/go-redis/v9"
)

type slotPublishFunc func(context.Context, queue.Message) error

func (p slotPublishFunc) Publish(ctx context.Context, msg queue.Message) error { return p(ctx, msg) }

func slotConfig() Config {
	return Config{Name: "billing", Rule: "30 1 * * *", Zone: "America/New_York", Redis: &redis.Client{}, LeaseKey: "test:billing", TTL: time.Second}
}

func TestSlotConfig(t *testing.T) {
	c := slotConfig()
	fn := func(context.Context, time.Time) error { return nil }
	for _, d := range []time.Duration{-1, 0, time.Second - time.Millisecond, time.Second + 1} {
		if _, err := NewSlotJob(c, d, fn); err == nil {
			t.Fatal("invalid retention", d)
		}
	}
	if _, err := NewSlotJob(c, time.Second, nil); err == nil {
		t.Fatal("nil action")
	}
	for _, bad := range []Config{{Name: c.Name, Rule: c.Rule}, {Name: c.Name, Rule: c.Rule, Redis: c.Redis, TTL: c.TTL}, {Name: c.Name, Rule: c.Rule, Redis: c.Redis, LeaseKey: c.LeaseKey}} {
		if _, err := NewSlotJob(bad, time.Second, fn); err == nil {
			t.Fatal("missing distributed lease")
		}
	}
}

func TestSlotTiming(t *testing.T) {
	c := slotConfig()
	s, err := NewSlotJob(c, time.Hour, func(context.Context, time.Time) error { t.Fatal("invalid tick reached handler"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2020, 1, 1, 6, 30, 0, 0, time.UTC)
	for _, tick := range []time.Time{{}, due.Add(time.Nanosecond), due.Add(time.Second), due.Add(time.Hour), time.Date(2100, 1, 1, 6, 30, 0, 0, time.UTC)} {
		if err := s.RunAt(t.Context(), tick); err == nil {
			t.Fatal("unexpected tick", tick)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(s.RunAt(ctx, due), context.Canceled) || !errors.Is(s.Run(ctx), context.Canceled) {
		t.Fatal("cancellation lost")
	}
}

func TestSlotPublisher(t *testing.T) {
	c := slotConfig()
	input := map[string]string{"topic": "深圳"}
	var messages []string
	publish := slotPublishFunc(func(ctx context.Context, m queue.Message) error {
		if err := m.Validate(); err != nil || m.Name != "invoice" {
			t.Errorf("invalid message %v %v", m, err)
		}
		messages = append(messages, m.ID+" "+string(m.Payload))
		m.Payload[0] = '!'
		return nil
	})
	if _, err := NewSlotPublisher(c, time.Minute, nil, "invoice", input); err == nil {
		t.Fatal("nil publisher")
	}
	if _, err := NewSlotPublisher(c, time.Minute, publish, "", input); err == nil {
		t.Fatal("unnamed message")
	}
	if _, err := NewSlotPublisher(c, time.Minute, publish, "invoice", make(chan int)); err == nil {
		t.Fatal("invalid payload")
	}
	for _, name := range []string{" billing", "billing ", strings.Repeat("a", 235)} {
		bad := c
		bad.Name = name
		if _, err := NewSlotPublisher(bad, time.Minute, publish, "invoice", input); err == nil {
			t.Fatal("invalid schedule name", name)
		}
	}
	s, err := NewSlotPublisher(c, time.Minute, publish, "invoice", input)
	if err != nil {
		t.Fatal(err)
	}
	input["topic"] = "changed"
	for _, sec := range []int64{123, 123, 124} {
		if err = s.job.invoke(t.Context(), time.Unix(sec, 0).UTC()); err != nil {
			t.Fatal(err)
		}
	}
	const first = `billing:123 {"topic":"深圳"}`
	if !slices.Equal(messages, []string{first, first, `billing:124 {"topic":"深圳"}`}) {
		t.Fatal(messages)
	}
}

// Execute the same pinned PHP parser used by the M4 lab with current Go code.
// No recorded output is used as a substitute for running the reference.
func TestHyperfSlot(t *testing.T) {
	if os.Getenv("M12_PHP") != "1" {
		t.Skip("requires isolated Hyperf runtime")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute PHP runtime")
	}
	out, err := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "../labs/scheduler/reference.php", "parse").CombinedOutput()
	if err != nil {
		t.Fatalf("PHP parser: %v %s", err, out)
	}
	var ref map[string][]string
	if err = json.Unmarshal(out, &ref); err != nil {
		t.Fatalf("PHP JSON: %v %s", err, out)
	}
	data, err := os.ReadFile("../labs/scheduler/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][4]string
	if err = json.Unmarshal(data, &cases); err != nil || len(cases) != 18 || len(cases) != len(ref) {
		t.Fatal("cron sample mismatch", err)
	}
	for _, row := range cases {
		c := slotConfig()
		c.Name, c.Rule, c.Zone = row[0], row[1], row[3]
		expected, exists := ref[c.Name]
		if !exists {
			t.Fatal(c.Name, "missing")
		}
		j, e := NewSlotJob(c, time.Minute, func(context.Context, time.Time) error { return nil })
		if expected == nil {
			if e == nil || c.Name != "bad_rule" {
				t.Fatal("unexpected rejection", c.Name, e)
			}
			continue
		}
		if e != nil {
			t.Fatal(c.Name, e)
		}
		date, e := time.Parse(time.RFC3339, row[2])
		if e != nil {
			t.Fatal(e)
		}
		times, e := j.job.Times(date)
		if e != nil {
			t.Fatal(e)
		}
		var actual []string
		for _, tick := range times {
			actual = append(actual, tick.Format("2006-01-02T15:04:05-07:00"))
		}
		if !slices.Equal(actual, expected) {
			t.Fatalf("%s PHP %v Go %v", c.Name, expected, actual)
		}
	}
	t.Log("Hyperf Crontab Parser and Go agree on 18 cases including repeated seconds, DST folds, day matching and invalid rule")
}
