package modelcache

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hyperf/hf/cache"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
)

type entry struct{ ID, Label string }

func TestInvalidMapping(t *testing.T) {
	if _, err := New[entry, string](nil, time.Minute, nil, nil); err == nil {
		t.Fatal("missing mapping")
	}
}

func TestLiveModelCache(t *testing.T) {
	if os.Getenv("M9_LIVE") != "1" {
		t.Skip("requires disposable MySQL and Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	writer, closeWriter, err := orderstore.Open()
	must(err)
	defer closeWriter()
	reader, closeReader, err := orderstore.Open()
	must(err)
	defer closeReader()
	rc, closeRedis, err := orderstore.Cache()
	must(err)
	defer closeRedis()
	// Two independent pools point to one isolated database. No replica lag is simulated.
	must(database.ConfigurePool(writer, database.PoolOptions{MaxOpen: 1, MaxIdle: 1, Lifetime: time.Minute}))
	must(database.ConfigurePool(reader, database.PoolOptions{MaxOpen: 1, MaxIdle: 1}))
	router, err := database.NewRouter(writer, reader)
	must(err)
	s := router.Session()
	var writerID, readerID int64
	must(s.Primary().QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&writerID))
	must(s.Reader().QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&readerID))
	if writerID == readerID || s.Reader() != reader {
		t.Fatal("pools not independent")
	}
	_, err = writer.ExecContext(ctx, "CREATE TEMPORARY TABLE hf_memo (id VARCHAR(30) PRIMARY KEY, label VARCHAR(50))")
	must(err)
	store, err := cache.New(rc, "m9_model")
	must(err)
	id := func(v entry) string { return v.ID }
	memo, err := New(store, time.Minute, id, func(k string) string { return k })
	must(err)
	must(memo.Forget(ctx, "42"))
	defer memo.Forget(ctx, "42")
	repo, err := database.NewRepository(database.Model[entry]{Table: "hf_memo", Key: "id", Columns: []string{"label"},
		Values: func(v entry) []any { return []any{v.Label} }, Dest: func(v *entry) []any { return []any{&v.ID, &v.Label} }})
	must(err)
	model, err := orm.New(repo, orm.Options[entry, string]{Key: id, AfterCommit: memo.AfterCommit})
	must(err)
	must(repo.Insert(ctx, writer, "42", entry{"42", "base"}))
	calls := 0
	load := func(ctx context.Context, db database.Executor, key string) (entry, error) {
		calls++
		return model.Find(ctx, db, key)
	}
	check := func(session *database.Session, want string) {
		t.Helper()
		got, e := memo.Find(ctx, session, "42", load)
		if e != nil || got.Label != want {
			t.Fatal(got, want, e)
		}
	}
	check(s, "base")
	check(s, "base")
	if calls != 1 {
		t.Fatal("expected one fill")
	}
	rollback := errors.New("rollback")
	out := s.Within(ctx, func(tx *transaction.Scope) error {
		if s.Reader() != tx || s.Primary() != tx || !s.BypassCache() {
			return errors.New("transaction not pinned")
		}
		if result := s.Within(ctx, nil); result.State != transaction.NotStarted || result.Err == nil {
			return errors.New("invalid reentry")
		}
		if err := model.Update(ctx, tx, entry{"42", "uncommitted"}); err != nil {
			return err
		}
		check(s, "uncommitted")
		// A separate reader must still see the old cache while this writer holds its transaction.
		check(router.Session(), "base")
		return rollback
	})
	if out.State != transaction.RolledBack || !errors.Is(out.Err, rollback) || s.Reader() != reader || s.BypassCache() {
		t.Fatal("rollback", out)
	}
	check(s, "base")
	if calls != 2 {
		t.Fatal("rollback polluted shared cache")
	}
	post := errors.New("observer unavailable")
	last := false
	out = s.Within(ctx, func(tx *transaction.Scope) error {
		tx.AfterCommit(func(context.Context) error { return post })
		tx.AfterCommit(func(context.Context) error { panic("observer") })
		if err := model.Update(ctx, tx, entry{"42", "committed"}); err != nil {
			return err
		}
		tx.AfterCommit(func(context.Context) error { last = s.Reader() == writer && s.BypassCache(); return nil })
		return nil
	})
	if out.State != transaction.Committed || !errors.Is(out.Err, post) || !last || s.Reader() != writer {
		t.Fatal("lost callback or commit", out)
	}
	if _, hit, e := store.Get(ctx, "42"); e != nil || hit {
		t.Fatal("invalidation skipped", e)
	}
	check(s, "committed")
	if _, hit, e := store.Get(ctx, "42"); e != nil || hit {
		t.Fatal("sticky read filled cache")
	}
	check(router.Session(), "committed")
	if calls != 4 {
		t.Fatal(calls)
	}
	must(store.Set(ctx, "42", []byte(`{"ID":"43","Label":"wrong"}`), time.Minute))
	if _, e := memo.Find(ctx, router.Session(), "42", load); !errors.Is(e, ErrIdentity) {
		t.Fatal("cross-key cache", e)
	}
	check(s, "committed")
	held, err := writer.Conn(ctx)
	must(err)
	small, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	_, err = writer.Conn(small)
	stop()
	must(held.Close())
	if !errors.Is(err, context.DeadlineExceeded) || writer.Stats().WaitCount < 1 {
		t.Fatal("no pool backpressure", err)
	}
	must(writer.PingContext(ctx))
	t.Log("two MySQL pools, bounded wait, single fill, transactional bypass, rollback retained value, committed invalidation survived observer error and panic, sticky reads and key check passed")
}
