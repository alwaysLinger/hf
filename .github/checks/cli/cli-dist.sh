#!/usr/bin/env bash
# Build CI archives on Linux. Publication is a separate, manual decision.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0
version=$(cat VERSION)
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+-(alpha([.][0-9]+)?|beta[.][1-9][0-9]*)$ ]]
case ${2:-preview} in
    preview) stamp="$version+preview"; prefix="hf-$version-preview"; kind=preview ;;
    beta)
        [[ $version == *-beta.* && ${GITHUB_SHA:-} =~ ^[0-9a-f]{40}$ ]]
        stamp=$version
        prefix="hf-$version"
        kind="beta candidate"
        ;;
    *) echo "expected preview or beta" >&2; exit 2 ;;
esac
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
printf 'hf %s %s\nGo toolchain: %s\nSource: https://github.com/hyperf/hf\nCommit: %s\n' \
  "$version" "$kind" "$(go env GOVERSION)" "${GITHUB_SHA:-local}" > "$work/BUILD.txt"
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
    os=${target%/*}
    arch=${target#*/}
    GOOS="$os" GOARCH="$arch" go build -mod=readonly -buildvcs=false -trimpath \
        -ldflags="-s -w -X main.version=$stamp" -o "$work/hf" ./cmd/hf
    python3 .github/checks/cli/check-licenses.py --check --hf "$work/hf"
    base="$prefix-$os-$arch"
    tar -C "$work" --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner \
        -cf - hf licenses BUILD.txt | gzip -n > "$out/$base.tar.gz"
    if [[ "$target" == "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" ]]; then
        mkdir "$work/unpacked"
        tar -C "$work/unpacked" -xzf "$out/$base.tar.gz"
        "$work/unpacked/hf" version | grep -F "hf $stamp "
        "$work/unpacked/hf" doctor .
    fi
done
(cd "$out"; sha256sum ./*.tar.gz > SHA256SUMS; sha256sum -c SHA256SUMS)
