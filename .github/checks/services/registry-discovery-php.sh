#!/usr/bin/env bash
# Compare selection ordering against the pinned Hyperf load balancers.
set -euo pipefail
: "${HYPERF_PHP_HOME:?provide the PHP runtime from php/runtime/setup.sh}"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
curl -fsSL --retry 2 --max-time 30 --proto '=https' \
 https://raw.githubusercontent.com/markrogoyski/math-php/c064e80bfc4039b812f6b29bacebb07dfb5a049f/src/Algebra.php -o "$tmp/Algebra.php"
echo "9057155469c5e64b88c94c6fda473d7e6acf51655492a6dec8fb52aaa7c7be2e  $tmp/Algebra.php" | sha256sum -c --quiet -
cat > "$tmp/check.php" <<'PHP'
<?php
declare(strict_types=1);

use Hyperf\LoadBalancer\Node;
use Hyperf\LoadBalancer\RoundRobin;
use Hyperf\LoadBalancer\WeightedRoundRobin;

require __DIR__ . '/Algebra.php';
$path = getenv('HYPERF_PHP_HOME') . '/hyperf/src/load-balancer/src/';
foreach (['Node', 'LoadBalancerInterface', 'AbstractLoadBalancer', 'RoundRobin', 'WeightedRoundRobin'] as $file) {
    require $path . $file . '.php';
}
$nodes = [new Node('A', 80, 3), new Node('B', 80, 1)];
$first = new RoundRobin($nodes);
$second = new RoundRobin($nodes);
$order = $first->select()->host . $second->select()->host;
$weighted = new WeightedRoundRobin($nodes);
$cycle = '';
for ($i = 0; $i < 8; ++$i) {
    $cycle .= $weighted->select()->host;
}
printf("Hyperf RoundRobin two instances=%s, WeightedRoundRobin 3:1=%s\n", $order, $cycle);
if ($order !== 'AB' || $cycle !== 'BAAABAAA') {
    throw new RuntimeException('PHP fixture changed');
}
PHP
"$HYPERF_PHP_HOME/bin/php" "$tmp/check.php"
