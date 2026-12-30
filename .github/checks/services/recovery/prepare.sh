#!/usr/bin/env bash
# bash prepare.sh "$RUNNER_TEMP/hf-recovery" on a fresh ubuntu-24.04 amd64 runner
set -euo pipefail
umask 077
[[ $(dpkg --print-architecture) == amd64 && ${1-} == /* ]]
mkdir -m 700 -- "$1"
cd -- "$1"
base=$(pwd -P)
download() {
    curl -fsSL --retry 3 --max-time 180 --proto '=https' --proto-redir '=https' "$1" -o "$2"
    printf '%s  %s\n' "$3" "$2" | sha256sum -c -
}
download 'https://deb.debian.org/debian/pool/main/r/redis/redis-tools_8.0.2-3+deb13u3_amd64.deb' redis.deb \
    ca91969383b5e9ea7f278dde513e2bc444914961e19e7d94cda7745a95f6686a
download 'https://deb.debian.org/debian/pool/main/libl/liblzf/liblzf1_3.6-4+b3_amd64.deb' liblzf.deb \
    1f7677f1098f9f643806d64a2ed54d14bcd5954e71b63c2aa1e9bb7bcd84d783
download 'https://releases.hashicorp.com/consul/1.20.6/consul_1.20.6_linux_amd64.zip' consul.zip \
    37fc6f213a44c6db3a2b912966fb1415939e9b189ce1bc1eb07b7f87449a28c2
dpkg-deb -x redis.deb .
dpkg-deb -x liblzf.deb .
# Match the local Debian multicall executable, selected by argv[0].
ln -s redis-check-rdb usr/bin/redis-server
echo 'b747f74364ce61350ce4d2cd0e38ca2eacbfa7fe6f3a2560483ab6403a2e8573  usr/bin/redis-server' | sha256sum -c -
lib=usr/lib/x86_64-linux-gnu
download 'https://deb.debian.org/debian/pool/main/j/jemalloc/libjemalloc2_5.3.0-3_amd64.deb' jemalloc.deb \
    e7d64919e620e8ea46960104efe1e9c977d751e5b610a5d89b0b51aeae9530d7
dpkg-deb -x jemalloc.deb .
export LD_LIBRARY_PATH="$base/$lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export REC_REDIS_SERVER="$base/usr/bin/redis-server"
export M5_CONSUL_ZIP="$base/consul.zip"
ldd "$REC_REDIS_SERVER"
"$REC_REDIS_SERVER" --version | tee redis-version.txt | grep -F 'v=8.0.2 '
printf 'export LD_LIBRARY_PATH=%q\nexport REC_REDIS_SERVER=%q\nexport M5_CONSUL_ZIP=%q\n' \
    "$LD_LIBRARY_PATH" "$REC_REDIS_SERVER" "$M5_CONSUL_ZIP" > env.sh
