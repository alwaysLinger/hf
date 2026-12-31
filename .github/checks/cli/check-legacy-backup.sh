#!/usr/bin/env bash
# Linux/amd64, after original.py verifies and extracts the preserved Beta ZIP.
set -euo pipefail
root=$(cd -P "$(dirname "$0")/../../.." && pwd)
if [[ $# != 1 || ${1:-} != /* || $(pwd -P) != "$root" || $(git rev-parse --show-toplevel) != "$root" ]]; then
    echo "run from the HF checkout root: bash .github/checks/cli/check-legacy-backup.sh /verified/assets" >&2
    exit 2
fi
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=
[[ $(go env GOHOSTOS GOHOSTARCH GOVERSION) == $'linux\namd64\ngo1.27.0' ]]
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
archive=hf-v0.1.0-beta.1-linux-amd64.tar.gz
original_module=$(python3 .github/checks/release/original.py --module)
digest=$(jq -er --arg name "$archive" '.candidate.checksums[$name]' .github/checks/release/candidate.json)
[[ -f "$1/$archive" && ! -L "$1/$archive" ]]
cp "$1/$archive" "$work/$archive"
printf '%s  %s\n' "$digest" "$work/$archive" | sha256sum --check
tar -xOzf "$work/$archive" hf > "$work/old-module"

legacy=605c4902d67394b73957589905a822fc78899ff1
compatible=8e199fe653f93293547ee88cd4cc241590958e45
mkdir "$work/legacy" "$work/compatible"
git --no-replace-objects archive "$legacy" src go.mod go.sum | tar -C "$work/legacy" -xf -
git --no-replace-objects archive "$compatible" | tar -C "$work/compatible" -xf -
build_hf() {
    (cd "$1" && go build -mod=readonly -trimpath -buildvcs=false -o "$work/$2" "$3")
}
build_hf "$work/legacy" old-entry ./src/cmd/hf
build_hf "$work/compatible" previous ./cmd/hf
build_hf "$root" current ./cmd/hf

cd "$work"
identity() {
    go version -m -json "$1" | jq -e --arg mod "$2" --arg entry "$2/$3" '
        .Path == $entry and .Main.Path == $mod and .Main.Replace == null and .GoVersion == "go1.27.0"
        and (.Settings | from_entries | .GOOS == "linux" and .GOARCH == "amd64")
    ' >/dev/null
    echo "$1: $2/$3"
    sha256sum "$1"
}
identity old-module "$original_module" src/cmd/hf
identity old-entry github.com/hyperf/hf src/cmd/hf
identity previous github.com/hyperf/hf cmd/hf
identity current github.com/hyperf/hf cmd/hf

rollback() {
    env -i PATH=/nonexistent GOPROXY=off GONOPROXY=none "$work/$1/hf" update --rollback
}
reject() {
    local bin="case-$1" message guard
    mkdir -m 700 "$bin"
    install -m 500 current "$bin/hf"
    install -m 600 "$1" "$bin/.hf.previous"
    # hfOwned requires owner execute permission. Holding a writer open on Linux
    # prevents execve of this copy even if the updater's identity check regresses.
    exec {guard}<>"$bin/.hf.previous"
    chmod 500 "$bin/.hf.previous"
    if message=$(rollback "$bin" 2>&1); then
        echo "accepted $1 backup" >&2
        exit 1
    fi
    exec {guard}>&-
    echo "$message"
    [[ $message == *"$2"* && $message == *"$work/$bin/.hf.previous"* ]]
    cmp current "$bin/hf"
    cmp "$1" "$bin/.hf.previous"
    echo "PASS $1 rejected, executable and backup unchanged"
}
reject old-module "unrecognized hf backup"
reject old-entry "legacy hf backup"

mv case-old-entry/.hf.previous saved-entry
install -m 500 previous case-old-entry/.hf.previous
rollback case-old-entry
cmp previous case-old-entry/hf
cmp current case-old-entry/.hf.previous
cmp old-entry saved-entry
echo "PASS offline rollback to $compatible after preserving the $legacy backup"
