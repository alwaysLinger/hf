#!/usr/bin/env bash
# Install into a fresh private directory. This does not start services.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
: "${HYPERF_PHP_HOME:?prepare the M4 Hyperf PHP runtime first}"
: "${M4_KAFKA_HOME:?set M4_KAFKA_HOME to a fresh absolute directory}"
[[ "$M4_KAFKA_HOME" = /* ]] || exit 2
mkdir "$M4_KAFKA_HOME"
cd "$M4_KAFKA_HOME"
curl -fsSL --proto '=https' --max-time 300 --retry 2 'https://archive.apache.org/dist/kafka/3.9.1/kafka_2.13-3.9.1.tgz' -o kafka.tgz
echo "1ea204ba73411737a275429ca976d440f007ff0957b90b19be41dc5a4bae52617267769be9f0b5791714d0b3c4c760605bd426faea39edd90763585523fa2cfe  kafka.tgz" | sha512sum -c -
tar -xzf kafka.tgz
ln -s kafka_2.13-3.9.1 kafka
cp "$here/composer.json" "$here/composer.lock" .
COMPOSER_HOME="$PWD/composer-home" "$HYPERF_PHP_HOME/bin/php" "$HYPERF_PHP_HOME/bin/composer.phar" install --no-dev --prefer-dist --no-scripts --no-plugins --no-progress --no-interaction
sha256sum -c --quiet "$here/phpkafka.sha256"
cd "$here"
GOWORK=off GOTOOLCHAIN=local go mod download
