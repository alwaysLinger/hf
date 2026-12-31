package database_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
)

// This driver exercises database/sql's bad-connection handling without a
// server. A retryable connection error is not a retryable transaction.
type outcomeDriver struct {
	commitErr, rollbackErr error
	commits, rollbacks     int
}

func (d *outcomeDriver) Driver() driver.Driver                        { return d }
func (d *outcomeDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *outcomeDriver) Open(string) (driver.Conn, error)             { return d, nil }
func (d *outcomeDriver) Close() error                                 { return nil }
func (d *outcomeDriver) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d *outcomeDriver) Begin() (driver.Tx, error)                    { return d, nil }
func (d *outcomeDriver) Commit() error                                { d.commits++; return d.commitErr }
func (d *outcomeDriver) Rollback() error                              { d.rollbacks++; return d.rollbackErr }

func TestM37CommitOutcomes(t *testing.T) {
	rejected := errors.New("rejected")
	post := errors.New("after commit")
	for _, tc := range []struct {
		name                       string
		fn, commit, rollback, hook error
		state                      transaction.State
		commits, rollbacks, hooks  int
	}{
		{"commit lost", nil, driver.ErrBadConn, nil, nil, transaction.Unknown, 1, 0, 0},
		{"rejected", rejected, nil, nil, nil, transaction.RolledBack, 0, 1, 0},
		{"rollback lost", rejected, nil, driver.ErrBadConn, nil, transaction.Unknown, 0, 1, 0},
		{"observer failed", nil, nil, nil, post, transaction.Committed, 1, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &outcomeDriver{commitErr: tc.commit, rollbackErr: tc.rollback}
			writer := sql.OpenDB(d)
			defer writer.Close()
			reader := new(sql.DB)
			router, err := database.NewRouter(writer, reader)
			if err != nil {
				t.Fatal(err)
			}
			s := router.Session()
			calls, hooks := 0, 0
			out := s.Within(t.Context(), func(tx *transaction.Scope) error {
				calls++
				tx.AfterCommit(func(context.Context) error { hooks++; return tc.hook })
				return tc.fn
			})
			if out.State != tc.state || calls != 1 || d.commits != tc.commits || d.rollbacks != tc.rollbacks || hooks != tc.hooks {
				t.Fatalf("outcome=%+v calls=%d commits=%d rollbacks=%d hooks=%d", out, calls, d.commits, d.rollbacks, hooks)
			}
			for _, cause := range []error{tc.fn, tc.commit, tc.rollback, tc.hook} {
				if cause != nil && !errors.Is(out.Err, cause) {
					t.Fatalf("missing %v in %v", cause, out.Err)
				}
			}
			sticky := tc.state != transaction.RolledBack
			want := reader
			if sticky {
				want = writer
			}
			if s.Reader() != want || s.BypassCache() != sticky || writer.Stats().InUse != 0 {
				t.Fatal("incorrect routing or connection retained after transaction")
			}
		})
	}
}

type cutReply struct {
	net.Conn
	armed, lost *atomic.Bool
}

func (c *cutReply) Read(buf []byte) (int, error) {
	if !c.armed.Swap(false) {
		return c.Conn.Read(buf)
	}
	// The next read after the callback is the reply to COMMIT. Consume
	// the uncompressed packet header and OK marker before disconnecting,
	// without handing a single byte of that reply back to the driver.
	var packet [5]byte
	if _, err := io.ReadFull(c.Conn, packet[:]); err != nil {
		return 0, err
	}
	c.lost.Store(packet[3] == 1 && packet[4] == 0)
	c.Conn.Close()
	return 0, io.EOF
}

func TestM37CommitReplyMySQL(t *testing.T) {
	if os.Getenv("M37_LIVE") != "1" {
		t.Skip("requires disposable MySQL on 127.0.0.1:13306")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const dsn = "m3:m3test@tcp(127.0.0.1:13306)/m3test?timeout=3s&readTimeout=5s&writeTimeout=3s"
	control, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	table := fmt.Sprintf("commit_reply_%d", time.Now().UnixNano())
	if _, err := control.ExecContext(ctx, "CREATE TABLE "+table+" (order_id INT PRIMARY KEY, amount INT NOT NULL) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := control.ExecContext(context.Background(), "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	}()
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var armed, lost atomic.Bool
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := new(net.Dialer).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &cutReply{conn, &armed, &lost}, nil
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writer := sql.OpenDB(connector)
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	reject := errors.New("business rollback")
	var first uint64
	for _, tc := range []struct {
		order         int
		state         transaction.State
		amount, hooks int
	}{
		{1, transaction.Unknown, 7, 0},
		{2, transaction.RolledBack, 0, 0},
		{3, transaction.Committed, 7, 1},
	} {
		calls, hooks := 0, 0
		var session uint64
		out := transaction.Within(ctx, writer, func(tx *transaction.Scope) error {
			calls++
			if err := tx.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&session); err != nil {
				return err
			}
			// A replay would double the amount instead of being hidden by
			// a primary-key collision.
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+table+" VALUES (?,7) ON DUPLICATE KEY UPDATE amount=amount+7", tc.order); err != nil {
				return err
			}
			tx.AfterCommit(func(context.Context) error { hooks++; return nil })
			switch tc.state {
			case transaction.Unknown:
				first = session
				armed.Store(true)
			case transaction.RolledBack:
				return reject
			}
			return nil
		})
		if out.State != tc.state || calls != 1 || hooks != tc.hooks || writer.Stats().InUse != 0 {
			t.Fatalf("order=%d outcome=%+v calls=%d hooks=%d pool=%+v", tc.order, out, calls, hooks, writer.Stats())
		}
		if tc.state != transaction.Unknown && session == first {
			t.Fatalf("failed session %d reused", first)
		}
		var wantErr, readErr error
		switch tc.state {
		case transaction.Unknown:
			if !lost.Load() {
				t.Fatal("COMMIT OK not intercepted")
			}
			wantErr = mysql.ErrInvalidConn
		case transaction.RolledBack:
			wantErr, readErr = reject, sql.ErrNoRows
		}
		if !errors.Is(out.Err, wantErr) {
			t.Fatalf("order=%d outcome=%+v", tc.order, out)
		}
		var amount int
		err := control.QueryRowContext(ctx, "SELECT amount FROM "+table+" WHERE order_id=?", tc.order).Scan(&amount)
		if !errors.Is(err, readErr) || amount != tc.amount {
			t.Fatalf("order=%d amount=%d err=%v", tc.order, amount, err)
		}
		t.Logf("order=%d state=%s calls=%d hooks=%d reconciled=%d", tc.order, out.State, calls, hooks, amount)
	}
}
