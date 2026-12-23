// Package lead is the shared business implementation for the two Go variants.
package lead

import (
	"context"
	"errors"
	"strings"
)

type Input struct {
	Tenant string `json:"tenant"`
	ID     string `json:"id"`
	Fail   bool   `json:"fail"` // Test-only second-write fault.
}
type Output struct {
	Tenant  string `json:"tenant"`
	ID      string `json:"id"`
	Created bool   `json:"created"`
}
type Service interface {
	Submit(ctx context.Context, in Input) (Output, error)
}
type Core struct{ st *Store }

//hf:provider
func NewCore(st *Store) *Core { return &Core{st: st} }

var ErrInvalid = errors.New("tenant and id must each be nonblank and at most 128 bytes")

func (in Input) valid() bool {
	return len(in.Tenant) <= 128 && len(in.ID) <= 128 && strings.TrimSpace(in.Tenant) != "" && strings.TrimSpace(in.ID) != ""
}

//hf:around Intercept
func (c *Core) Submit(ctx context.Context, in Input) (Output, error) {
	if !in.valid() {
		return Output{}, ErrInvalid
	}
	out := Output{Tenant: in.Tenant, ID: in.ID}
	err := c.st.WithinTx(ctx, func(ctx context.Context) error {
		tx := ctx.Value(txKey{}).(*scope).tx
		r, err := tx.ExecContext(ctx, queries[addLead], in.Tenant, in.ID, c.st.now().UnixMicro())
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			observe(ctx, "duplicate")
			return nil
		}
		observe(ctx, "lead")
		version := 1
		if in.Fail {
			version = 0
		}
		if _, err = tx.ExecContext(ctx, queries[addMessage], in.Tenant, in.ID, version); err != nil {
			return err
		}
		observe(ctx, "outbox")
		out.Created = true
		return nil
	})
	if err != nil {
		return Output{}, err
	}
	return out, nil
}
