#!/usr/bin/env bash
set -euo pipefail
umask 077
manifest="$(cd "$(dirname "$0")";pwd)/packages.sha256"
mkdir -- "${1:?usage: bash setup.sh NEW_POSTGRES_HOME}"
cd "$1"
while read -r sum url; do
 file="${url##*/}"
 curl -fsSL --proto '=https' --max-time 150 --retry 3 "$url" -o "$file"
 echo "$sum  $file" | sha256sum --check -
 dpkg-deb -x "$file" .
done <"$manifest"
export LD_LIBRARY_PATH="$PWD/usr/lib/x86_64-linux-gnu"
usr/lib/postgresql/17/bin/postgres --version
