package outbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/hyperf/hyperf-go/src/queue"
)

// InboxSchema is the MySQL receipt table for messages from external producers.
//
//go:embed inbox.sql
var InboxSchema string

// Inbox commits a receipt and local SQL effects together. No matching hf_jobs
// row is needed. Use the same subscriber across replicas. Replay generations
// share a receipt. Keep receipts for the full redelivery and replay horizon.
func (s Store) Inbox(subscriber string, fn Handler) (queue.Handler, error) {
	if s.DB == nil || fn == nil || subscriber == "" || len(subscriber) > 255 ||
		!utf8.ValidString(subscriber) || strings.TrimSpace(subscriber) != subscriber || strings.ContainsAny(subscriber, "\x00\r\n") {
		return nil, errors.New("outbox: require database, subscriber and handler")
	}
	return func(ctx context.Context, m queue.Message) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		original := m
		original.Generation = 0
		body, err := queue.Encode(original)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(body)
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Acquire the unique row before checking it. Do not rely on
		// RowsAffected, which changes with MySQL CLIENT_FOUND_ROWS.
		if _, err := tx.ExecContext(ctx, "INSERT INTO hf_inbox(subscriber,message_id,fingerprint) VALUES(?,?,?) ON DUPLICATE KEY UPDATE message_id=message_id", subscriber, m.ID, digest[:]); err != nil {
			return err
		}
		var saved []byte
		var completed int
		if err := tx.QueryRowContext(ctx, "SELECT fingerprint,completed FROM hf_inbox WHERE subscriber=? AND message_id=? FOR UPDATE", subscriber, m.ID).Scan(&saved, &completed); err != nil {
			return err
		}
		if !bytes.Equal(saved, digest[:]) || (completed != 0 && completed != 1) {
			return ErrMismatch
		}
		if completed == 1 {
			return tx.Commit()
		}
		if err := fn(ctx, tx, m); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE hf_inbox SET completed=1 WHERE subscriber=? AND message_id=? AND completed=0", subscriber, m.ID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrMismatch
		}
		return tx.Commit()
	}, nil
}
