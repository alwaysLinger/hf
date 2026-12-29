package lead

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

//go:embed schema.sql
var schema string

//go:embed queries.sql
var queryFile string

const (
	addLead = iota
	addMessage
	claimMessage
	sendMessage
	ackMessage
	queryCount
)

var queries = func() []string {
	var q []string
	for _, line := range strings.Split(queryFile, "\n") {
		s := strings.TrimSpace(line)
		if s != "" && !strings.HasPrefix(s, "--") {
			q = append(q, s)
		}
	}
	if len(q) != queryCount {
		panic("queries.sql must contain five single-line SQL statements")
	}
	return q
}()

type Store struct {
	MemoryCache
	db  *sql.DB
	now func() time.Time
}

func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "_txlock=immediate&_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_foreign_keys=on"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	// A deliberate single writer per Store. Other processes can still contend.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

type txKey struct{}
type scope struct {
	st    *Store
	tx    *sql.Tx
	depth int
}

// WithinTx supports sequential nesting in the same Store. Do not share the
// derived context with concurrent tasks or use it after the callback returns.
func (s *Store) WithinTx(ctx context.Context, f func(context.Context) error) (err error) {
	if current, _ := ctx.Value(txKey{}).(*scope); current != nil {
		if current.st != s {
			return errors.New("cross-store nesting is unsupported")
		}
		return current.nested(ctx, f)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			if e := tx.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
				err = errors.Join(err, e)
			}
			observe(ctx, "rollback")
		}
	}()
	observe(ctx, "begin")
	inner := context.WithValue(ctx, txKey{}, &scope{st: s, tx: tx})
	if err = f(inner); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	observe(ctx, "commit")
	return nil
}

func (sc *scope) nested(ctx context.Context, f func(context.Context) error) (err error) {
	child := *sc
	child.depth++
	sp := fmt.Sprintf("inner_%d", child.depth)
	if _, err = sc.tx.ExecContext(ctx, "SAVEPOINT "+sp); err != nil {
		return err
	}
	success := false
	defer func() {
		if !success {
			if _, e := sc.tx.ExecContext(ctx, "ROLLBACK TO "+sp); e != nil {
				_ = sc.tx.Rollback()
				err = errors.Join(err, e)
				return
			}
			observe(ctx, "savepoint.rollback")
		}
		if _, e := sc.tx.ExecContext(ctx, "RELEASE "+sp); e != nil {
			_ = sc.tx.Rollback()
			err = errors.Join(err, e)
			return
		}
		observe(ctx, "savepoint.release")
	}()
	observe(ctx, "savepoint")
	err = f(context.WithValue(ctx, txKey{}, &child))
	success = err == nil
	return err
}
