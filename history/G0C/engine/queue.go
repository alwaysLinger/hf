package engine

import (
	"context"
	"database/sql"
	"errors"
	"example.org/hgc/domain"
	"time"
)

type Event struct {
	Seq       int64  `json:"seq"`
	Tenant    string `json:"tenant"`
	ID        string `json:"id"`
	Version   int64  `json:"version"`
	Operation string `json:"operation"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	Done      bool   `json:"done"`
	Delivered bool   `json:"delivered"`
}
type Sink interface {
	Deliver(context.Context, Event) error
}
type SQLSink struct{ *Store }

func (s SQLSink) Deliver(ctx context.Context, e Event) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO hgc_delivery(seq,ns,operation) VALUES(?,?,?) ON DUPLICATE KEY UPDATE seq=seq", e.Seq, s.NS, e.Operation)
	return err
}

type Worker struct {
	Store *Store
	Sink  Sink
	Lease time.Duration
}

// Only the oldest unfinished event for a lead can proceed.
func (w Worker) claim(ctx context.Context) (Event, error) {
	s := w.Store
	var e Event
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	// Keep the eligibility scan nonlocking; lock a single primary key at a time.
	// Per-lead writes are serialized and acknowledgements only move forwards.
	const candidates = `SELECT e.seq FROM hgc_events e
 WHERE e.ns=? AND e.done=0 AND (e.until_at IS NULL OR e.until_at<=NOW(6))
 AND NOT EXISTS(SELECT 1 FROM hgc_events p WHERE p.ns=e.ns AND p.tenant=e.tenant AND p.lead_id=e.lead_id AND p.revision<e.revision AND p.done=0)
 ORDER BY e.seq LIMIT 32`
	rows, err := tx.QueryContext(ctx, candidates, s.NS)
	if err != nil {
		return e, err
	}
	var ids []int64
	for rows.Next() {
		var seq int64
		if err = rows.Scan(&seq); err != nil {
			rows.Close()
			return e, err
		}
		ids = append(ids, seq)
	}
	if err = rows.Err(); err != nil {
		return e, err
	}
	if err = rows.Close(); err != nil {
		return e, err
	}
	const pick = `SELECT seq,tenant,lead_id,revision,operation,state,attempts FROM hgc_events
 WHERE seq=? AND ns=? AND done=0 AND (until_at IS NULL OR until_at<=NOW(6))
 FOR UPDATE SKIP LOCKED`
	err = sql.ErrNoRows
	for _, id := range ids {
		err = tx.QueryRowContext(ctx, pick, id, s.NS).Scan(&e.Seq, &e.Tenant, &e.ID, &e.Version, &e.Operation, &e.State, &e.Attempts)
		if !errors.Is(err, sql.ErrNoRows) {
			break
		}
	}
	if err != nil {
		return e, err
	}
	e.Attempts++
	_, err = tx.ExecContext(ctx, "UPDATE hgc_events SET attempts=?,until_at=TIMESTAMPADD(MICROSECOND,?,NOW(6)) WHERE seq=?", e.Attempts, w.Lease.Microseconds(), e.Seq)
	if err != nil {
		return e, err
	}
	return e, tx.Commit()
}
func (w Worker) ack(ctx context.Context, e Event) error {
	r, err := w.Store.DB.ExecContext(ctx, "UPDATE hgc_events SET done=1,until_at=NULL WHERE ns=? AND seq=? AND attempts=? AND done=0 AND until_at>NOW(6)", w.Store.NS, e.Seq, e.Attempts)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("stale lease")
	}
	return nil
}
func (w Worker) Once(ctx context.Context) (bool, error) {
	e, err := w.claim(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = w.Sink.Deliver(ctx, e); err != nil {
		return false, err
	}
	return true, w.ack(ctx, e)
}

type Snapshot struct {
	Tenant string `json:"tenant"`
	ID     string `json:"id"`
	Done   *bool  `json:"done"`
}

func (s *Store) Import(ctx context.Context, rows []Snapshot) error {
	if rows == nil {
		return domain.ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seen := map[[2]string]bool{}
	for _, r := range rows {
		k := [2]string{r.Tenant, r.ID}
		if r.Done == nil || !legacyKey(r.Tenant) || !legacyKey(r.ID) || seen[k] {
			return domain.ErrInvalid
		}
		seen[k] = true
		l := domain.Lead{Tenant: r.Tenant, ID: r.ID, Version: 1, State: "active"}
		if err = s.insert(ctx, tx, l); err != nil {
			if !errors.Is(err, domain.ErrConflict) {
				return err
			}
			var oldDone, delivered bool
			err = tx.QueryRowContext(ctx, `SELECT e.done,d.seq IS NOT NULL FROM hgc_leads l JOIN hgc_events e ON
    e.ns=l.ns AND e.tenant=l.tenant AND e.lead_id=l.lead_id AND l.revision=e.revision
    LEFT JOIN hgc_delivery d ON e.seq=d.seq
    WHERE l.ns=? AND l.tenant=? AND l.lead_id=? AND l.revision=1 AND l.title='' AND l.state='active' AND e.operation='create' FOR UPDATE`, s.NS, l.Tenant, l.ID).Scan(&oldDone, &delivered)
			if err != nil || oldDone != *r.Done || delivered != *r.Done {
				return domain.ErrConflict
			}
			continue
		}
		seq, e := s.enqueue(ctx, tx, l, "create")
		if e != nil {
			return e
		}
		if *r.Done {
			if _, e = tx.ExecContext(ctx, "INSERT INTO hgc_delivery(seq,ns,operation) VALUES(?,?,'create')", seq, s.NS); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "UPDATE hgc_events SET done=1 WHERE seq=?", seq); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func (s *Store) Dump(ctx context.Context) (any, error) {
	leads := []domain.Lead{}
	events := []Event{}
	rows, err := s.DB.QueryContext(ctx, "SELECT tenant,lead_id,title,state,revision FROM hgc_leads WHERE ns=? ORDER BY tenant,lead_id", s.NS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v domain.Lead
		if e := rows.Scan(&v.Tenant, &v.ID, &v.Title, &v.State, &v.Version); e != nil {
			return nil, e
		}
		leads = append(leads, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT e.seq,e.tenant,e.lead_id,e.revision,e.operation,e.state,e.attempts,e.done,d.seq IS NOT NULL FROM hgc_events e LEFT JOIN hgc_delivery d ON e.seq=d.seq WHERE e.ns=? ORDER BY e.seq`, s.NS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v Event
		if e := rows.Scan(&v.Seq, &v.Tenant, &v.ID, &v.Version, &v.Operation, &v.State, &v.Attempts, &v.Done, &v.Delivered); e != nil {
			return nil, e
		}
		events = append(events, v)
	}
	return map[string]any{"leads": leads, "events": events}, rows.Err()
}
