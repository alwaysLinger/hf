#!/usr/bin/env bash
# Run against fresh loopback-only processes. ZooKeeper is optional.
set -euo pipefail
umask 077
cd "$(dirname "$0")/../../.."
export GOWORK=off GOTOOLCHAIN=local GORACE=atexit_sleep_ms=0
unset M5_CONFIG_APOLLO M5_CONFIG_NACOS M5_CONFIG_ETCD M5_CONFIG_ZK M5_CONFIG_ZK_LIBS
unset M5_CONFIG_PHP
if [[ -n "${HYPERF_PHP_HOME:-}" ]]; then
    [[ "$HYPERF_PHP_HOME" == /* && -x "$HYPERF_PHP_HOME/bin/php" ]]
    echo "17361843be7859abc55ae844318e600e6aeb5bdfb1e88ee9b26f21a8371f695d  $HYPERF_PHP_HOME/hyperf/src/config-etcd/src/KV.php" | sha256sum -c --quiet -
    export M5_CONFIG_PHP="$HYPERF_PHP_HOME/bin/php"
fi
[[ "$(uname -sm)" == "Linux x86_64" ]]
[[ $# == 0 || ( $# == 1 && "$1" == "--zookeeper" ) ]] || exit 2
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
fetch() {
    curl --proto '=https' -fsSL --retry 2 --max-time 240 "$1" -o "$2"
}
if [[ -z "${M5_ETCD_TGZ:-}" ]]; then
    M5_ETCD_TGZ="$tmp/etcd.tar.gz"
    fetch https://github.com/etcd-io/etcd/releases/download/v3.5.21/etcd-v3.5.21-linux-amd64.tar.gz "$M5_ETCD_TGZ"
fi
echo "adddda4b06718e68671ffabff2f8cee48488ba61ad82900e639d108f2148501c  $M5_ETCD_TGZ" | sha256sum -c --quiet -
tar -xzf "$M5_ETCD_TGZ" --strip-components=1 -C "$tmp" etcd-v3.5.21-linux-amd64/etcd
if [[ "${1:-}" == "--zookeeper" ]]; then
    if [[ -z "${M5_KAFKA_TGZ:-}" ]]; then
        M5_KAFKA_TGZ="$tmp/kafka.tar.gz"
        fetch https://archive.apache.org/dist/kafka/3.9.1/kafka_2.13-3.9.1.tgz "$M5_KAFKA_TGZ"
    fi
    echo "1ea204ba73411737a275429ca976d440f007ff0957b90b19be41dc5a4bae52617267769be9f0b5791714d0b3c4c760605bd426faea39edd90763585523fa2cfe  $M5_KAFKA_TGZ" | sha512sum -c --quiet -
    tar -xzf "$M5_KAFKA_TGZ" -C "$tmp" kafka_2.13-3.9.1/libs
    test -f "$tmp/kafka_2.13-3.9.1/libs/zookeeper-3.8.4.jar"
    export M5_CONFIG_ZK_LIBS="$tmp/kafka_2.13-3.9.1/libs/*"
    echo 'ZooKeeper 3.8.4 via Kafka 3.9.1 jars'
fi
go version
go vet ./configcenter
"$tmp/etcd" --version | sed -n '1p'
python3 .github/checks/services/registry-config.py "$tmp"
