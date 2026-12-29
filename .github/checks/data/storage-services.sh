#!/usr/bin/env bash
# Linux x86-64. Use only with the isolated MySQL instance from the live suite.
set -euo pipefail
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
lab=$(mktemp -d)
pid=
finish() {
    if [[ -n $pid ]]; then
        kill "$pid" 2>/dev/null || true
        wait "$pid" || true
    fi
    rm -rf -- "$lab"
}
trap finish EXIT
python3 -m venv "$lab/venv"
python="$lab/venv/bin/python"
"$python" -m pip install --disable-pip-version-check -q boto3==1.35.99 openapi-spec-validator==0.7.2
"$python" -m openapi_spec_validator modules/checkout/testdata/*.openapi.json
(
    cd "$lab"
    curl -fLsS --retry 3 --max-time 240 https://dl.rustfs.com/artifacts/rustfs/release/rustfs-linux-x86_64-gnu-v1.1.0.zip -o rustfs.zip
    echo '09ff3c593fea638645f071605716335203fc10c4fa6ee7b3855dc3be14819068  rustfs.zip' | sha256sum -c -
    unzip -q rustfs.zip rustfs
    chmod +x rustfs
    curl -fLsS --retry 3 --max-time 300 https://artifacts.elastic.co/downloads/elasticsearch/elasticsearch-8.17.0-linux-x86_64.tar.gz -o elastic.tar.gz
    echo 'c59a6655a42417a8521c6b4c5227e6fb2e59570ac1f7bfec94d01fbcdb7e7d1ca8aae4927a46c52c1e1bcd77c5a697407e3c9785ca548c45ded9cce442ac2528  elastic.tar.gz' | sha512sum -c -
    tar xzf elastic.tar.gz
)
export M6_ES_URL=http://127.0.0.1:19276 M6_RUSTFS_BIN="$lab/rustfs"
ES_JAVA_OPTS="-Xms384m -Xmx384m -XX:ActiveProcessorCount=2" \
    "$lab/elasticsearch-8.17.0/bin/elasticsearch" -Ediscovery.type=single-node \
    -Expack.security.enabled=false -Expack.ml.enabled=false -Eingest.geoip.downloader.enabled=false \
    -Enetwork.host=127.0.0.1 -Ehttp.port=19276 -Etransport.port=19376 -Expack.watcher.enabled=false >"$lab/es.log" 2>&1 &
pid=$!
for _ in {1..120}; do
    kill -0 "$pid" 2>/dev/null || break
    if curl -fs --max-time 2 "$M6_ES_URL/" > /dev/null; then
        "$python" .github/checks/data/storage.py
        exit 0
    fi
    sleep 1
done
tail -50 "$lab/es.log" >&2
exit 1
