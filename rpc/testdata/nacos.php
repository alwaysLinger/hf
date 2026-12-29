<?php

declare(strict_types=1);

use Hyperf\Di\Container;
use Hyperf\LoadBalancer\LoadBalancerManager;
use Hyperf\LoadBalancer\WeightedRoundRobin;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\IdGenerator\IdGeneratorInterface;
use Hyperf\RpcClient\ServiceClient;
use Hyperf\ServiceGovernance\DriverManager;
use Hyperf\ServiceGovernanceNacos\ConfigProvider;

const REGISTRY = 'nacos';
require __DIR__ . '/registry.php';

function weightedQuotes(Container $container, string $name, int $count): void
{
    // Keep the JSON-RPC ID and the handler's request ID aligned for each
    // weighted call. The Consul fixture tests independent identifiers.
    $context = $container->get(Context::class);
    $container->set(IdGeneratorInterface::class, new class($context) implements IdGeneratorInterface {
        public function __construct(private Context $context) {}

        public function generate(): string
        {
            return $this->context->get('request_id');
        }
    });
    $algorithm = 'weighted-round-robin';
    $client = new ServiceClient($container, $name, PROTOCOL, [
        'service_interface' => PricingService::class,
        'load_balancer' => $algorithm,
    ]);
    $pool = $container->get(LoadBalancerManager::class)->getInstance($name, $algorithm);
    check($pool instanceof WeightedRoundRobin && $pool->isAutoRefresh(), 'missing registry-backed weighted pool');
    // Preserve the driver's actual order. Hyperf starts at the second item
    // when there are two nodes, and Nacos does not promise a sorted list.
    $nodes = $pool->getNodes();
    check($nodes !== [], 'no healthy providers');
    foreach ($nodes as $node) {
        check($node->host === '127.0.0.1' && $node->weight > 0, 'unexpected provider');
    }
    $ids = $sequence = [];
    for ($i = 1; $i <= $count; ++$i) {
        $ids[] = $id = "php-$i";
        $context->setData(['request_id' => $id]);
        $reply = $client->quote(ORDER_ID, AMOUNT);
        check($reply['id'] === ORDER_ID && $reply['amount'] === AMOUNT, 'quote mismatch');
        $sequence[] = $reply['node'];
    }
    report([
        'nodes' => $sequence,
        'ids' => $ids,
        'ports' => array_column($nodes, 'port'),
        'weights' => array_column($nodes, 'weight'),
    ]);
}

[, $mode, $origin, $name, $group, $namespace] = $argv;
foreach ([$name, $group, $namespace] as $key) {
    check(preg_match('/^[a-zA-Z0-9_-]+$/D', $key) === 1, 'invalid service, group or namespace');
}

$options = [
    'version' => '1.4.7',
    'grpc' => ['enable' => false],
    'group_name' => $group,
    'namespace_id' => $namespace,
    'ephemeral' => true,
    'heartbeat' => 2,
    // The upstream Nacos HTTP provider constructs its own Guzzle client.
    'guzzle' => ['config' => ['proxy' => '', 'timeout' => 3, 'allow_redirects' => false, 'http_errors' => false]],
];
runRegistry($origin, $name, (new ConfigProvider())(), $options, static function (Container $container) use ($mode, $origin, $name, $argv) {
    if ($mode === 'nodes') {
        $driver = $container->get(DriverManager::class)->get(REGISTRY);
        report($driver->getNodes($origin, $name, ['protocol' => PROTOCOL]));
    } elseif ($mode === 'client') {
        check(in_array($argv[6], ['2', '8'], true), 'unexpected number of calls');
        weightedQuotes($container, $name, (int) $argv[6]);
    } else {
        check(in_array($mode, ['server', 'orders'], true) && in_array($argv[6], ['A', 'B', 'bad'], true)
            && preg_match('/^[a-zA-Z0-9_-]+$/D', $argv[7]) === 1, 'invalid mode, node or registration id');
        serve($container, $name, $argv[6], $argv[7], $mode === 'orders');
    }
});
