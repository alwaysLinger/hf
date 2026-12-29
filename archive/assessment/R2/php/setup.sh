#!/usr/bin/env bash
# Standalone reproduction build for Linux x86-64. Never overwrite an existing installation.
set -euo pipefail
umask 077
src="$(cd -- "$(dirname -- "$0")" && pwd)"
home="${HYPERF_PHP_HOME:-/tmp/hfphp-app}"
[[ "$(uname -sm)" == "Linux x86_64" ]] || { echo 'This installer uses the official Linux x86-64 Swoole CLI archive.' >&2; exit 1; }
[[ "$home" == /* ]] || { echo 'Use an absolute HYPERF_PHP_HOME path.' >&2; exit 1; }
for file in queries.sql schema.sql; do
    if [[ -f "$src/../lead/$file" ]]; then
        cmp "$src/sql/$file" "$src/../lead/$file" || { echo 'Shared SQL changed. Align both sides before comparing.' >&2; exit 1; }
    fi
done
mkdir "$home" || { echo 'Choose a fresh, non-existent HYPERF_PHP_HOME.' >&2; exit 1; }
cd "$home"
mkdir bin root hyperf
download() {
    curl --fail --location --silent --show-error --retry 3 --connect-timeout 15 --max-time 240 "$1" -o "$2"
    printf '%s  %s\n' "$3" "$2" | sha256sum --check -
}
download 'https://github.com/swoole/swoole-cli/releases/download/v6.3.2.0/swoole-cli-v6.3.2-linux-x64.tar.xz' swoole.tar.xz ebf69e6d980c87e54d83224049383ac2186ea18b3d519d011120d794abe36919
download 'https://getcomposer.org/download/2.11.4/composer.phar' bin/composer.phar 564e8ef1c09f08d3e3244b652e61379ee5153a8ea014debce0490ac9f81ec8de
download 'https://codeload.github.com/hyperf/hyperf/tar.gz/refs/tags/v3.2.9' hyperf.tar.gz 5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33
download 'https://codeload.github.com/hyperf/hyperf-skeleton/tar.gz/refs/tags/v3.2.0' skeleton.tar.gz ffad511d59f4be911689bd13e4856c5fb72203d14a35ec4cba46e7e15a933877
tar -xJf swoole.tar.xz -C bin swoole-cli LICENSE
ln -s swoole-cli bin/php
tar -xzf hyperf.tar.gz -C hyperf --strip-components=1
tar -xzf skeleton.tar.gz -C root --strip-components=1
cp -R "$src/app" "$src/config" "$src/composer.json" "$src/composer.lock" "$src/initialize.php" "$src/sql/"*.sql root/
cp -R "$src/probes" root/
cd root
export COMPOSER_HOME="$home/composer-home"
export PATH="$home/bin:$PATH"
if [[ -n "${SSL_CERT_FILE:-}" ]]; then export COMPOSER_CAFILE="$SSL_CERT_FILE"; fi
php -d swoole.use_shortname=Off "$home/bin/composer.phar" install --no-dev --prefer-dist --no-plugins --no-scripts --no-progress --no-interaction
php -d swoole.use_shortname=Off bin/hyperf.php list >/dev/null
php -r 'printf("PHP %s / Swoole %s / SQLite %s\n",PHP_VERSION,SWOOLE_VERSION,(new PDO("sqlite::memory:"))->query("SELECT sqlite_version()")->fetchColumn());'
