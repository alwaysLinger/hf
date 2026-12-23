package main

import (
	"errors"
	"example.org/hgc/domain"
	"strings"
	"testing"
)

func TestBehavior(t *testing.T) {
	spec := routes()
	for _, c := range []string{"create", "get", "update", "delete"} {
		count := 0
		for _, v := range spec.CRUD {
			if v == c {
				count++
			}
		}
		if count != 1 {
			t.Errorf("bad CRUD %s", c)
		}
	}
	type c struct {
		label, state, why, want string
		err                     error
	}
	for _, name := range []string{"withdraw", "restore"} {
		from, to := "active", "withdrawn"
		if name == "restore" {
			from, to = to, from
		}
		var f domain.Rule
		count := 0
		for _, a := range spec.Actions {
			if a.Name == name {
				f = a.Rule
				count++
			}
		}
		if f == nil || count != 1 {
			t.Errorf("action %s missing/duplicated", name)
			continue
		}
		reserved := c{"reserved", from, " 永久撤回 ", to, nil}
		if name == "restore" {
			reserved.err = domain.ErrConflict
		}
		for _, tc := range []c{
			{"valid", from, "想修改", to, nil}, {"ascii", from, "OK", to, nil}, {"unicode", from, "  🔔房　", to, nil}, {"limit", from, strings.Repeat("好", 30), to, nil},
			{"long", from, strings.Repeat("好", 31), "", domain.ErrInvalid}, {"short", from, "　好 ", "", domain.ErrInvalid}, {"empty", from, "\t\n", "", domain.ErrInvalid},
			{"wrong", to, "理由", "", domain.ErrConflict}, {"order", "deleted", "", "", domain.ErrConflict}, reserved,
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				got, e := f(domain.Lead{State: tc.state}, domain.Input{Reason: tc.why})
				if !errors.Is(e, tc.err) || e == nil && got != tc.want {
					t.Errorf("got %q,%v want %q,%v", got, e, tc.want, tc.err)
				}
			})
		}
	}
}
