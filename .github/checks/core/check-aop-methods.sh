#!/usr/bin/env bash
# Probe in isolation. Never change the consumer module's language version.
set -eu
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cat >"$dir/probe.go" <<'GO'
package probe

type Hook struct{}
type Meta struct{}

func (Hook) With[T any](name string, value T) Hook { return Hook{} }
func (Hook) WithFunc[T any](name string, fn func() T) Hook { return Hook{} }
func (Hook) WithMetaFunc[T any](name string, fn func(Meta) T) Hook { return Hook{} }

var _ = Hook{}.With("x", 1).
 WithFunc("y", func() string { return "" }).
 WithMetaFunc("z", func(Meta) bool { return true })
GO
go version
if go tool compile -lang=go1.26 -o "$dir/out.o" "$dir/probe.go" >"$dir/error" 2>&1; then
 echo "unexpected acceptance in Go 1.26 mode" >&2
 exit 1
fi
grep -E 'method must have no type parameters|generic method requires go1.27' "$dir/error"
case "$(go env GOVERSION)" in
 go1.26*) exit 0 ;;
esac
go tool compile -lang=go1.27 -o "$dir/out.o" "$dir/probe.go"
echo "typed With methods compiled in Go 1.27 mode"
