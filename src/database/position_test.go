package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestPositionScope(t *testing.T) {
	r, _ := NewRouter(new(sql.DB))
	other, _ := NewRouter(new(sql.DB))
	for _, p := range []MySQLPosition{{}, {r, ""}, {other, "foreign"}} {
		if s, err := r.SessionAfterMySQL(t.Context(), p); err == nil || s != nil {
			t.Fatal("accepted invalid position")
		}
	}
	p := MySQLPosition{r, "local"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.SessionAfterMySQL(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s, err := r.SessionAfterMySQL(t.Context(), p)
	if err != nil || s.Reader() != r.writer || !s.BypassCache() {
		t.Fatal("primary only", err)
	}
}
