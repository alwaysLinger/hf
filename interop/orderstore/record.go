package orderstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"
)

type Record struct {
	ID       string          `json:"id"`
	Tenant   string          `json:"tenant"`
	Note     *string         `json:"note"`
	Amount   string          `json:"amount"`
	PlacedAt string          `json:"placed_at"`
	Payload  json.RawMessage `json:"payload"`
	Version  int             `json:"version"`
}

var money = regexp.MustCompile("^-?(0|[1-9][0-9]{0,15})[.][0-9]{4}$")
var tenant = regexp.MustCompile("^[a-z0-9_-]{1,24}$")

const Clock = "2006-01-02 15:04:05.000000"

func (r Record) Valid() bool {
	t, e := time.Parse(Clock, r.PlacedAt)
	n, err := strconv.ParseUint(r.ID, 10, 64)
	return err == nil && n != 0 && strconv.FormatUint(n, 10) == r.ID && r.Version == 1 && tenant.MatchString(r.Tenant) && money.MatchString(r.Amount) && r.Amount != "-0.0000" && e == nil && t.Year() >= 1000 && t.Format(Clock) == r.PlacedAt && (r.Note == nil || utf8.RuneCountInString(*r.Note) <= 64) && json.Valid(r.Payload)
}
func (r Record) Same(b Record) bool {
	var x, y any
	a := json.NewDecoder(bytes.NewReader(r.Payload))
	a.UseNumber()
	z := json.NewDecoder(bytes.NewReader(b.Payload))
	z.UseNumber()
	if a.Decode(&x) != nil || z.Decode(&y) != nil || !reflect.DeepEqual(x, y) {
		return false
	}
	r.Payload = nil
	b.Payload = nil
	return reflect.DeepEqual(r, b)
}

type Writer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}
type Reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func Insert(c context.Context, q Writer, r Record) error {
	if !r.Valid() {
		return errors.New("invalid order")
	}
	_, e := q.ExecContext(c, "INSERT INTO m3_orders (id, tenant, note, amount, placed_at, payload, version) VALUES (?,?,?,?,?,?,?)", r.ID, r.Tenant, r.Note, r.Amount, r.PlacedAt, string(r.Payload), r.Version)
	return e
}
func Read(c context.Context, q Reader, id string) (*Record, error) {
	var r Record
	var when time.Time
	var raw []byte
	e := q.QueryRowContext(c, "SELECT id,tenant,note,amount,placed_at,payload,version FROM m3_orders WHERE id=?", id).Scan(&r.ID, &r.Tenant, &r.Note, &r.Amount, &when, &raw, &r.Version)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	r.PlacedAt = when.UTC().Format(Clock)
	r.Payload = raw
	return &r, nil
}

type Item struct {
	ID      string   `json:"id"`
	Version int      `json:"version"`
	Skus    []string `json:"skus"`
}
type Page struct {
	SQL      string   `json:"sql"`
	Bindings []string `json:"bindings"`
	Total    int      `json:"total"`
	Items    []Item   `json:"items"`
}
type Filter struct {
	Tenant string `json:"tenant"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

func (f Filter) Build() (string, []string, error) {
	if f.Limit <= 0 || f.Limit > 100 || f.Offset < 0 {
		return "", nil, errors.New("page outside test contract")
	}
	return fmt.Sprintf("select * from `m3_orders` where `tenant` = ? order by `id` asc limit %d offset %d", f.Limit, f.Offset), []string{f.Tenant}, nil
}
func List(c context.Context, db *sql.DB, f Filter) (Page, error) {
	out := Page{Items: []Item{}}
	q, b, e := f.Build()
	if e != nil {
		return out, e
	}
	out.SQL = q
	out.Bindings = b
	if e = db.QueryRowContext(c, "SELECT count(*) FROM m3_orders WHERE tenant=?", b[0]).Scan(&out.Total); e != nil {
		return out, e
	}
	rows, e := db.QueryContext(c, q, b[0])
	if e != nil {
		return out, e
	}
	defer rows.Close()
	idx := map[string]int{}
	args := []any{}
	params := ""
	for rows.Next() {
		v := Item{Skus: []string{}}
		var drop any
		if e = rows.Scan(&v.ID, &drop, &drop, &drop, &drop, &drop, &v.Version); e != nil {
			return out, e
		}
		idx[v.ID] = len(out.Items)
		out.Items = append(out.Items, v)
		if params != "" {
			params += ","
		}
		params += "?"
		args = append(args, v.ID)
	}
	if e = rows.Err(); e != nil || len(args) == 0 {
		return out, e
	}
	lines, e := db.QueryContext(c, "SELECT order_id,sku FROM m3_lines WHERE order_id IN ("+params+") ORDER BY id", args...)
	if e != nil {
		return out, e
	}
	defer lines.Close()
	for lines.Next() {
		var id, sku string
		if e = lines.Scan(&id, &sku); e != nil {
			return out, e
		}
		i := idx[id]
		out.Items[i].Skus = append(out.Items[i].Skus, sku)
	}
	return out, lines.Err()
}
