package di

import (
	"fmt"
	"strings"
	"testing"
)

type namedService interface{ Name() string }
type namedImplementation struct{ shared *int }

func (*namedImplementation) Name() string { return "name" }

func TestM15Bind(t *testing.T) {
	alias := Bind[namedService, *namedImplementation]
	service := func(r *Registry) error {
		return Provide(r, func(c *Container) (*namedImplementation, error) {
			shared, e := Get[*int](c)
			return &namedImplementation{shared}, e
		})
	}
	releases := 0
	c, err := Build(alias, service, func(r *Registry) error {
		return Provide(r, func(c *Container) (*int, error) { return new(int), c.Own(func() error { releases++; return nil }) })
	})
	if err != nil {
		t.Fatal(err)
	}
	first, e1 := Get[namedService](c)
	concrete, e2 := Get[*namedImplementation](c)
	fresh, e3 := Make[namedService](c)
	if e1 != nil || e2 != nil || e3 != nil || first != concrete || fresh == first || fresh.(*namedImplementation).shared != concrete.shared {
		t.Fatal("alias lifetime", e1, e2, e3)
	}
	if c.Close() != nil || c.Close() != nil || releases != 1 {
		t.Fatal(releases)
	}
	for _, tc := range []struct {
		providers []Provider
		want      string
	}{
		{[]Provider{alias}, "no provider"},
		{[]Provider{alias, alias}, "duplicate"},
		{[]Provider{Bind[any, *namedImplementation]}, "cannot bind"},
		{[]Provider{Bind[fmt.Stringer, *namedImplementation]}, "cannot bind"},
		{[]Provider{Bind[namedService, namedService]}, "cannot bind"},
	} {
		if _, err := Build(tc.providers...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %s: %v", tc.want, err)
		}
	}
	t.Log("interface get shared, make fresh, dependency shared, one cleanup")
}
