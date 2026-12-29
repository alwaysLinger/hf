package di

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestM19SeparateBinding(t *testing.T) {
	separate := BindSeparate[namedService, *namedImplementation]
	planned := errors.New("second acquisition failed")
	for _, fail := range []bool{false, true} {
		var acquired int
		var closed []int
		target := func(r *Registry) error {
			return ProvideResource(r, func(c *Container) (*namedImplementation, func() error, error) {
				acquired++
				id := acquired
				release := func() error {
					closed = append(closed, id)
					return nil
				}
				if fail && id == 2 {
					return nil, release, planned
				}
				return &namedImplementation{&id}, release, nil
			})
		}
		c, err := Build(target, separate)
		if fail {
			if c != nil || !errors.Is(err, planned) || !slices.Equal(closed, []int{2, 1}) {
				t.Fatalf("rollback: %v closed %v", err, closed)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		root, err1 := Get[namedService](c)
		targetRoot, err2 := Get[*namedImplementation](c)
		if err1 != nil || err2 != nil || root == targetRoot || acquired != 2 {
			t.Fatal("expected distinct roots", err1, err2, acquired)
		}
		if _, err := Make[namedService](c); !errors.Is(err, ErrResourceScope) || !slices.Equal(closed, []int{3}) {
			t.Fatalf("transient release: %v closed %v", err, closed)
		}
		if c.Close() != nil || c.Close() != nil || !slices.Equal(closed, []int{3, 2, 1}) {
			t.Fatal("release order", closed)
		}
	}
	cycle := func(r *Registry) error {
		return Provide(r, func(c *Container) (*namedImplementation, error) {
			_, err := Get[namedService](c)
			return nil, err
		})
	}
	for _, tc := range []struct {
		providers []Provider
		want      string
	}{
		{[]Provider{separate}, "no provider"},
		{[]Provider{separate, separate}, "duplicate"},
		{[]Provider{BindSeparate[any, *namedImplementation]}, "cannot bind"},
		{[]Provider{separate, cycle}, "cycle"},
	} {
		if _, err := Build(tc.providers...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("wanted %s, got %v", tc.want, err)
		}
	}
	t.Log("DI separate binding: 2 resource lifecycles and 4 rejected graphs")
}

func TestM20CleanupCause(t *testing.T) {
	start, release, rollback := errors.New("acquire"), errors.New("release"), errors.New("rollback")
	var closed []int
	acquired := 0
	c, err := Build(func(r *Registry) error {
		return ProvideResource(r, func(*Container) (*namedImplementation, func() error, error) {
			acquired++
			id := acquired
			close := func() error {
				closed = append(closed, id)
				if id == 2 {
					panic(rollback)
				}
				return release
			}
			if id == 2 {
				return nil, close, start
			}
			return &namedImplementation{&id}, close, nil
		})
	}, BindSeparate[namedService, *namedImplementation])
	if c != nil || !errors.Is(err, start) || !errors.Is(err, release) || !errors.Is(err, rollback) || !slices.Equal(closed, []int{2, 1}) {
		t.Fatalf("rollback: %v closed %v", err, closed)
	}
}
