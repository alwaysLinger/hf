package dialects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm/modelcache"
)

func TestInvalidationsPostgreSQL(t *testing.T) {
	if os.Getenv("M27_LIVE") != "1" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", pgLab)
	check(t, err)
	defer db.Close()
	const key = "tenant\x00key"
	if table := os.Getenv("M27_CHILD_TABLE"); table != "" {
		outbox, err := modelcache.NewInvalidationsFor(database.PostgreSQL, db, table, func(context.Context, string) error {
			os.Exit(27) // Stop after the commit and before the cache delete.
			return nil
		})
		check(t, err)
		result := transaction.Within(ctx, db, func(tx *transaction.Scope) error { return outbox.Enqueue(ctx, tx, key) })
		t.Fatal("expected child exit", result)
	}
	table := fmt.Sprintf("invalidations_%d", time.Now().UnixNano())
	failed := errors.New("cache unavailable")
	q, err := modelcache.NewInvalidationsFor(database.PostgreSQL, db, table, func(context.Context, string) error { return failed })
	check(t, err)
	_, err = db.ExecContext(ctx, q.Migration(1).Up)
	check(t, err)
	defer db.ExecContext(context.Background(), "DROP TABLE "+table)
	count := func(want int) {
		t.Helper()
		var n int
		check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n))
		if n != want {
			t.Fatalf("pending %d, want %d", n, want)
		}
	}
	result := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := q.Enqueue(ctx, tx, key); err != nil {
			return err
		}
		return failed
	})
	if result.State != transaction.RolledBack || !errors.Is(result.Err, failed) {
		t.Fatal(result)
	}
	count(0)
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInvalidationsPostgreSQL$")
	child.Env = append(os.Environ(), "M27_CHILD_TABLE="+table)
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 27 {
		t.Fatalf("child: %v %s", err, output)
	}
	count(1)
	if n, err := q.Replay(ctx, 1); n != 0 || !errors.Is(err, failed) {
		t.Fatal(n, err)
	}
	var attempts int
	check(t, db.QueryRowContext(ctx, "SELECT attempts FROM "+table).Scan(&attempts))
	if attempts != 1 {
		t.Fatal(attempts)
	}
	entered, release := make(chan struct{}, 2), make(chan struct{})
	q, err = modelcache.NewInvalidationsFor(database.PostgreSQL, db, table, func(ctx context.Context, got string) error {
		if got != key {
			return errors.New("binary key changed")
		}
		entered <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	check(t, err)
	type replay struct {
		n   int
		err error
	}
	results := make(chan replay, 2)
	for range 2 {
		go func() {
			n, err := q.Replay(ctx, 1)
			results <- replay{n, err}
		}()
	}
	for range 2 {
		select {
		case <-entered:
		case result := <-results:
			t.Fatal("worker exited before barrier", result)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(release)
	total := 0
	for range 2 {
		r := <-results
		check(t, r.err)
		total += r.n
	}
	if total != 1 {
		t.Fatal("duplicate acknowledgement", total)
	}
	count(0)
	t.Log("rollback=0 pending, committed exit recovered, failures retained, concurrent callbacks=2 acknowledgements=1")
}
