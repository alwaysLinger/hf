package schedule_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/huangdijia/hyperf-go/src/dag"
	"github.com/huangdijia/hyperf-go/src/schedule"
	"github.com/redis/go-redis/v9"
)

func noop(context.Context) error { return nil }
func job(t *testing.T, c schedule.Config, fn func(context.Context) error) *schedule.Job {
	t.Helper()
	j, e := schedule.New(c, fn)
	if e != nil {
		t.Fatal(e)
	}
	return j
}
func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, v); e != nil {
		t.Fatal(e)
	}
}

func TestHyperfFixtures(t *testing.T) {
	// Original PHP reference and exact input rows from the migration lab.
	var rows [][4]string
	var want map[string][]string
	readJSON(t, "../labs/scheduler/cases.json", &rows)
	readJSON(t, "../../plans/m4/scheduler/evidence/php.json", &want)
	if len(rows) != 18 || len(want) != len(rows) {
		t.Fatal("fixture drift")
	}
	var differences []string
	for _, row := range rows {
		k, rule, date, zone := row[0], row[1], row[2], row[3]
		expected, ok := want[k]
		if !ok {
			t.Fatal("missing PHP observation", k)
		}
		m, err := time.Parse(time.RFC3339, date)
		if err != nil {
			t.Fatal(err)
		}
		for _, native := range []bool{false, true} {
			j, err := schedule.New(schedule.Config{Name: k, Rule: rule, Zone: zone, Native: native}, noop)
			var got []string
			if err == nil {
				times, e := j.Times(m)
				if e != nil {
					t.Fatal(e)
				}
				got = make([]string, 0, len(times))
				for _, dt := range times {
					got = append(got, dt.Format("2006-01-02T15:04:05-07:00"))
				}
			}
			if !reflect.DeepEqual(got, expected) {
				if native {
					differences = append(differences, k)
				} else {
					t.Errorf("%s: got %v (%v), want %v", k, got, err, expected)
				}
			}
		}
	}
	if !slices.Equal(differences, []string{"list_reverse_duplicate", "only_monthday", "only_weekday"}) {
		t.Fatal(differences)
	}
	t.Logf("Hyperf %d/%d, native differences %v", len(rows), len(rows), differences)
}

func TestValidation(t *testing.T) {
	for _, rule := range []string{"TZ=UTC", "1/5 * * * * *", "* * * * * 7", "0,,1 * * * * *", "*/0 * * * *", "0 1 * * mon"} {
		if _, e := schedule.New(schedule.Config{Name: "x", Rule: rule}, noop); e == nil {
			t.Errorf("accepted %q", rule)
		}
	}
	const rule = "0 * * * *"
	for _, c := range []schedule.Config{
		{Rule: rule}, {Name: "x", Rule: rule, Zone: "no/such_zone"},
		{Name: "x", Rule: rule, TTL: time.Second},
		{Name: "x", Rule: rule, Redis: &redis.Client{}, LeaseKey: "x", TTL: time.Microsecond},
		{Name: "x", Rule: rule, Redis: &redis.Client{}, TTL: time.Second},
	} {
		if _, e := schedule.New(c, noop); e == nil {
			t.Fatal("accepted invalid config")
		}
	}
	c := schedule.Config{Name: "x", Rule: rule}
	if _, e := schedule.New(c, nil); e == nil {
		t.Fatal("accepted nil action")
	}
	if _, e := job(t, c, noop).Times(time.Unix(1, 0)); e == nil {
		t.Fatal("expected boundary error")
	}
}

func TestLoopSkipsOverlapAndDuplicateInstants(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var seconds []int
		start := time.Now()
		j := job(t, schedule.Config{Name: "x", Rule: "3,1,1,2,0 * * * * *"}, func(context.Context) error {
			seconds = append(seconds, int(time.Since(start)/time.Second))
			if len(seconds) == 1 {
				time.Sleep(1500 * time.Millisecond)
			}
			if len(seconds) == 3 {
				cancel()
			}
			return nil
		})
		if e := j.Run(ctx); !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
		if !slices.Equal(seconds, []int{1, 3, 60}) {
			t.Fatal(seconds)
		}
	})
}

func TestConcurrentAndCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{})
		j := job(t, schedule.Config{Name: "x", Rule: "* * * * * *"}, func(c context.Context) error {
			close(started)
			<-c.Done()
			return c.Err()
		})
		ended := make(chan error, 1)
		go func() { ended <- j.Run(ctx) }()
		<-started
		if e := j.RunOnce(ctx); !errors.Is(e, schedule.ErrOverlap) {
			t.Fatal(e)
		}
		if e := j.Run(ctx); !errors.Is(e, schedule.ErrOverlap) {
			t.Fatal(e)
		}
		cancel()
		if e := <-ended; !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
		if e := j.RunOnce(ctx); !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	})
}

func TestCancelWaitingAndActionErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		j := job(t, schedule.Config{Name: "x", Rule: "* * * * *"}, func(context.Context) error { t.Fatal("too early"); return nil })
		if e := j.Run(ctx); !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal(e)
		}
		fault := errors.New("job failed")
		attempts := 0
		j = job(t, schedule.Config{Name: "x", Rule: "* * * * * *"}, func(context.Context) error {
			attempts++
			if attempts == 1 {
				panic("bad action")
			}
			return fault
		})
		if e := j.Run(t.Context()); e == nil || !strings.Contains(e.Error(), "bad action") {
			t.Fatal(e)
		}
		if e := j.Run(t.Context()); !errors.Is(e, fault) || attempts != 2 {
			t.Fatal(e)
		}
	})
}

func TestScheduledGraphShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		var stopped, downstream bool
		g, err := dag.New(2,
			dag.Node{Name: "load", Run: func(ctx context.Context) error { <-ctx.Done(); stopped = true; return ctx.Err() }},
			dag.Node{Name: "apply", DependsOn: []string{"load"}, Run: func(context.Context) error { downstream = true; return nil }},
		)
		if err != nil {
			t.Fatal(err)
		}
		j := job(t, schedule.Config{Name: "sync", Rule: "* * * * * *"}, func(ctx context.Context) error { _, err := g.Run(ctx); return err })
		if err := j.Run(ctx); !errors.Is(err, context.DeadlineExceeded) || !stopped || downstream {
			t.Fatalf("stop=%v downstream=%v err=%v", stopped, downstream, err)
		}
	})
}
