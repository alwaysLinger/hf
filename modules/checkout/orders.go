package checkout

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/aspect"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/kernel"
	"github.com/hyperf/hf/web"
	"github.com/redis/go-redis/v9"
	"io"
	"net/http"
	"os"
)

// Database remains callable by older assemblies. New ones use shopresources.
func Database() (*sql.DB, func() error, error) { return orderstore.Open() }

// Cache remains callable by older assemblies. New ones use shopresources.
func Cache() (*redis.Client, func() error, error) { return orderstore.Cache() }

type Service struct {
	db  *sql.DB
	bus *event.NamedDispatcher
}

type OrderWriter interface {
	Submit(context.Context, *Request) (*Result, error)
}

//hyperf:bind OrderWriter
func NewService(db *sql.DB, b *event.NamedDispatcher) *Service { return &Service{db, b} }

type Request struct {
	Record orderstore.Record
	Fault  string
	Steps  []string
}

//hyperf:provide scoped
func NewRequest(context.Context) *Request { return &Request{} }

type Result struct {
	ID     string   `json:"id"`
	State  string   `json:"state"`
	Status int      `json:"-"`
	Steps  []string `json:"steps"`
}

//hyperf:event
type Committed struct {
	Tenant, ID string
	Steps      *[]string
}

//hyperf:listen 20
func Invalidate(c context.Context, e *Committed, rc *redis.Client) error {
	*e.Steps = append(*e.Steps, "event", "cache.del")
	return rc.Del(c, orderstore.CacheKey(e.Tenant, e.ID)).Err()
}

// Pending work survives a crash. The receiver (DEL) is idempotent.
// Concurrent relays serialize on the outbox row. A crash between DEL and
// its acknowledgement can repeat DEL; no exactly-once delivery is assumed.
func (s *Service) deliver(c context.Context, id string, steps *[]string) error {
	o := transaction.Within(c, s.db, func(q *transaction.Scope) error {
		var tenant string
		var sent int
		if e := q.QueryRowContext(c, "SELECT tenant,sent FROM m3_outbox WHERE order_id=? FOR UPDATE", id).Scan(&tenant, &sent); e != nil {
			return e
		}
		if sent == 1 {
			*steps = append(*steps, "already_sent")
			return nil
		}
		if e := kernel.Publish(c, s.bus, &Committed{tenant, id, steps}); e != nil {
			return e
		}
		_, e := q.ExecContext(c, "UPDATE m3_outbox SET sent=1 WHERE order_id=?", id)
		return e
	})
	return o.Err
}

var before = errors.New("controlled rollback")
var after = errors.New("controlled delivery failure")

type method = aspect.Method[*Request, *Result]

func guard(_ string, next method) method {
	return func(c context.Context, in *Request) (*Result, error) {
		in.Steps = append(in.Steps, "guard")
		if !in.Record.Valid() {
			return &Result{in.Record.ID, "invalid", 422, in.Steps}, nil
		}
		return next(c, in)
	}
}
func audit(_ string, next method) method {
	return func(c context.Context, in *Request) (*Result, error) {
		in.Steps = append(in.Steps, "audit.in")
		out, e := next(c, in)
		if out != nil {
			out.Steps = append(out.Steps, "audit.out")
		}
		return out, e
	}
}

//hyperf:weave Submit once guard:50 audit:10
func (s *Service) submit(c context.Context, in *Request) (*Result, error) {
	r := in.Record
	end := func(state string, status int) (*Result, error) { return &Result{r.ID, state, status, in.Steps}, nil }
	step := func(v string) { in.Steps = append(in.Steps, v) }
	dup := false
	o := transaction.Within(c, s.db, func(t *transaction.Scope) error {
		step("begin")
		if err := orderstore.Insert(c, t, r); err != nil {
			var m *mysql.MySQLError
			dup = errors.As(err, &m) && m.Number == 1062
			return err
		}
		step("insert")
		if _, err := t.ExecContext(c, "INSERT INTO m3_outbox(order_id,tenant) VALUES(?,?)", r.ID, r.Tenant); err != nil {
			return err
		}
		if _, err := t.ExecContext(c, "INSERT INTO m4_outbox(event_id,order_id,tenant,version,amount,note) VALUES(?,?,?,?,?,?)", "order:"+r.ID+":1", r.ID, r.Tenant, r.Version, r.Amount, r.Note); err != nil {
			return err
		}
		if os.Getenv("HF_AUDIT_JOBS") == "1" {
			if err := enqueueAudit(c, t, r.ID); err != nil {
				return err
			}
		}
		step("outbox")
		if in.Fault == "before" {
			return before
		}
		t.AfterCommit(func(ctx context.Context) error {
			step("commit")
			if in.Fault == "after" {
				return after
			}
			return s.deliver(ctx, r.ID, &in.Steps)
		})
		return nil
	})
	if o.State == transaction.Committed {
		if o.Err != nil {
			return end("pending", 202)
		}
		return end("committed", 201)
	}
	if o.State == transaction.RolledBack && errors.Is(o.Err, before) {
		step("rollback")
		return end("rolled_back", 409)
	}
	if dup && (o.State == transaction.RolledBack || o.State == transaction.Unknown) {
		old, e := orderstore.Read(c, s.db, r.ID)
		if e != nil || old == nil {
			return end("unknown", 503)
		}
		if !old.Same(r) {
			return end("conflict", 409)
		}
		step("replay")
		if e = s.deliver(c, r.ID, &in.Steps); e != nil {
			return end("pending", 202)
		}
		return end("replayed", 200)
	}
	return end("unknown", 503)
}

//hyperf:route POST /orders
func Post(r *http.Request, s OrderWriter, input *Request) (web.Response, error) {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if e := d.Decode(&input.Record); e != nil || d.Decode(new(any)) != io.EOF {
		return web.Text(400, "invalid body"), nil
	}
	if os.Getenv("M3_INJECT") == "1" {
		input.Fault = r.Header.Get("X-M3-Fault")
	}
	out, e := s.Submit(r.Context(), input)
	if e != nil {
		return web.Response{}, e
	}
	b, e := json.Marshal(out)
	res := web.Text(out.Status, string(b))
	res.Headers.Set("Content-Type", "application/json")
	return res, e
}

//hyperf:command drain
func Drain(c context.Context, args []string, s *Service) (string, error) {
	rows, e := s.db.QueryContext(c, "SELECT order_id FROM m3_outbox WHERE sent=0 ORDER BY order_id LIMIT 100")
	if e != nil {
		return "", e
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return "", e
		}
		ids = append(ids, id)
	}
	if e = rows.Err(); e != nil {
		return "", e
	}
	for _, id := range ids {
		if e = s.deliver(c, id, &[]string{}); e != nil {
			return "", e
		}
	}
	return fmt.Sprintf("{\"processed\":%d}", len(ids)), nil
}
