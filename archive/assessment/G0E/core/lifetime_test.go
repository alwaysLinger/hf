package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func trace(e *Env) string {
	var tags []string
	for _, step := range e.Read() {
		tags = append(tags, step.Tag)
	}
	return strings.Join(tags, " ")
}

func TestLifetime(t *testing.T) {
	for _, builder := range []struct {
		name  string
		build func(*Env) (*App, func(), error)
	}{{"manual", Build}, {"generated", BuildGenerated}} {
		for _, pair := range []struct{ fail, want string }{
			{"journal", "open:journal"},
			{"store", "open:journal open:store close:journal"},
			{"service", "open:journal open:store open:service close:store close:journal"},
			{"", "open:journal open:store open:service close:store close:journal"},
		} {
			t.Run(builder.name+"/"+pair.fail, func(t *testing.T) {
				e := &Env{Fail: pair.fail}
				a, release, err := builder.build(e)
				if pair.fail != "" {
					if a != nil || release != nil || !errors.Is(err, ErrOpen) {
						t.Fatal("expected startup failure")
					}
				} else {
					if a == nil || release == nil || err != nil {
						t.Fatal("expected successful startup")
					}
					var group sync.WaitGroup
					for range 8 {
						group.Go(release)
					}
					group.Wait()
				}
				if got := trace(e); got != pair.want {
					t.Fatalf("want %s got %s", pair.want, got)
				}
				t.Log(trace(e))
			})
		}
	}
}

// Calling a method through its original receiver never goes through a decorated field.
type nested struct {
	inner     Action
	decorated Action
}

func (n *nested) direct(c context.Context, in Input) (Result, error)  { return n.inner(c, in) }
func (n *nested) through(c context.Context, in Input) (Result, error) { return n.decorated(c, in) }
func TestCallBoundary(t *testing.T) {
	e := new(Env)
	n := &nested{inner: func(c context.Context, in Input) (Result, error) { e.Note(c, "body"); return Result{}, nil }}
	n.decorated = chain(n.inner, []Middleware{Audit(e), Validate(e)})
	for _, tt := range []struct {
		name     string
		f        Action
		id, want string
		err      error
	}{
		{"direct", n.direct, "", "body", nil},
		{"decorated", n.through, "", "enter validate audit:error", ErrInvalid},
		{"allowed", n.through, "ok", "enter validate body audit:ok", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e.Reset()
			_, err := tt.f(context.Background(), Input{tt.id})
			t.Log(trace(e))
			if !errors.Is(err, tt.err) || trace(e) != tt.want {
				t.Fatal("unexpected call path", err, trace(e))
			}
		})
	}
}
