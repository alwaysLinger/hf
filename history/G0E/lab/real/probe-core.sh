#!/usr/bin/env bash
# Run with the same Go binary used by both upstream applications.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../../core"
export GOWORK=off GOTOOLCHAIN=local
go version
grep '^go ' go.mod
grep '^type Action ' model.go
if go list -mod=readonly .; then
  echo 'Local toolchain accepted the core module.'
else
  echo 'Local toolchain did not accept the core module.'
fi
