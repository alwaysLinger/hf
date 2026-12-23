package lead

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const lease = 5 * time.Second

var ErrLeaseLost = errors.New("another consumer owns this delivery attempt")

type message struct {
	tenant, id string
	attempt    int64
}

// A single UPDATE ... RETURNING both selects and leases the next available row.
func (s *Store) claim(ctx context.Context) (message, error) {
	now := s.now()
	var msg message
	err := s.db.QueryRowContext(ctx, queries[claimMessage], now.Add(lease).UnixMicro(), now.UnixMicro()).Scan(&msg.tenant, &msg.id, &msg.attempt)
	return msg, err
}

// Delivery is a durable local sink. A real downstream must also accept the
// (tenant,id) idempotency key or support reconciliation.
func (s *Store) send(ctx context.Context, m message) error {
	_, err := s.db.ExecContext(ctx, queries[sendMessage], m.tenant, m.id, s.now().UnixMicro())
	return err
}
func (s *Store) ack(ctx context.Context, m message) error {
	res, err := s.db.ExecContext(ctx, queries[ackMessage], m.tenant, m.id, m.attempt)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrLeaseLost
	}
	return nil
}

// ConsumeOne returns true once a message was leased. Delivery or acknowledgement
// errors leave it recoverable at lease expiry. Empty polls return (false,nil).
func (s *Store) ConsumeOne(ctx context.Context) (bool, error) {
	if ctx.Value(txKey{}) != nil {
		return false, errors.New("do not consume before committing the transaction")
	}
	m, err := s.claim(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	observe(ctx, "claim")
	if err = s.send(ctx, m); err != nil {
		return true, err
	}
	observe(ctx, "deliver")
	if err = s.ack(ctx, m); err != nil {
		return true, err
	}
	observe(ctx, "ack")
	return true, nil
}
