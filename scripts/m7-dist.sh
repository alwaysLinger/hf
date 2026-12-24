#!/usr/bin/env bash
# Build CI preview archives on Linux. Publication is a separate, manual decision.
set -euo pipefail
cd "$(dirname "$0")/.."
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0
version=$(cat VERSION)
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+-alpha([.][0-9]+)?$ ]]
out=${1:-out/hf}
[[ ! -e "$out" ]] || { echo "choose a fresh output directory" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$out"
out=$(cd "$out" && pwd -P)
mod=$(go list -mod=readonly -m -f '{{.Dir}}' golang.org/x/mod)
goroot=$(go env GOROOT)
mkdir -p "$work/licenses"
cp LICENSE.hyperf "$work/licenses/"
for f in LICENSE PATENTS; do
    cp "$mod/$f" "$work/licenses/x-mod-$f"
    cp "$goroot/$f" "$work/licenses/Go-$f"
done
printf 'hf %s preview\nGo toolchain: %s\nSource: https://github.com/huangdijia/hyperf-go\nCommit: %s\n' \
  "$version" "$(go env GOVERSION)" "${GITHUB_SHA:-local}" > "$work/BUILD.txt"
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
    os=${target%/*}
    arch=${target#*/}
    GOOS="$os" GOARCH="$arch" go build -mod=readonly -buildvcs=false -trimpath \
        -ldflags="-s -w -X main.version=$version+preview" -o "$work/hf" ./src/cmd/hf
    python3 scripts/m7-licenses.py --check --hf "$work/hf"
    base="hf-$version-preview-$os-$arch"
    tar -C "$work" --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner \
        -cf - hf licenses BUILD.txt | gzip -n > "$out/$base.tar.gz"
    if [[ "$target" == "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" ]]; then
        mkdir "$work/unpacked"
        tar -C "$work/unpacked" -xzf "$out/$base.tar.gz"
        "$work/unpacked/hf" version | grep -F "hf $version+preview "
        "$work/unpacked/hf" doctor .
    fi
done
(cd "$out"; sha256sum ./*.tar.gz > SHA256SUMS; sha256sum -c SHA256SUMS)
