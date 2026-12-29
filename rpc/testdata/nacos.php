<?php

declare(strict_types=1);

use Hyperf\Di\Container;
use Hyperf\LoadBalancer\Exception\NoNodesAvailableException;
use Hyperf\LoadBalancer\LoadBalancerManager;
use Hyperf\LoadBalancer\WeightedRoundRobin;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\IdGenerator\IdGeneratorInterface;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcClient\ServiceClient;
use Hyperf\ServiceGovernance\DriverManager;
use Hyperf\ServiceGovernanceNacos\ConfigProvider;
use Swoole\Coroutine;

const REGISTRY = 'nacos';
require __DIR__ . '/registry.php';

/** @return array{ServiceClient, WeightedRoundRobin, Context} */
function weightedClient(Container $container, string $name): array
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
    return [$client, $pool, $context];
}

function weightedQuotes(Container $container, string $name, int $count): void
{
    [$client, $pool, $context] = weightedClient($container, $name);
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

function refreshQuotes(Container $container, string $name): void
{
    [$client, $pool, $context] = weightedClient($container, $name);
    $portA = 0;
    check(stream_set_blocking(STDIN, false), 'cannot read parent commands asynchronously');
    foreach (['A', 'stale', 'drain', 'empty', 'B'] as $phase) {
        if ($phase === 'stale' || $phase === 'drain') {
            // Keep refreshing while the parent withdraws A and drains it.
            $deadline = hrtime(true) + 20_000_000_000;
            while (($command = fgets(STDIN)) === false) {
                check(!feof(STDIN) && hrtime(true) < $deadline, "missing $phase command");
                Coroutine::sleep(0.025);
            }
            check($command === "$phase\n", 'unexpected parent command');
        } elseif ($phase === 'empty' || $phase === 'B') {
            $deadline = hrtime(true) + 12_000_000_000;
            $count = $phase === 'empty' ? 0 : 1;
            while (count($pool->getNodes()) !== $count) {
                check(hrtime(true) < $deadline, "timed out waiting for $phase");
                Coroutine::sleep(0.025);
            }
        }
        $context->setData(['request_id' => "php-$phase"]);
        if ($phase === 'empty') {
            try {
                $client->quote(ORDER_ID, AMOUNT);
                throw new RuntimeException('unexpected quote from empty snapshot');
            } catch (NoNodesAvailableException) {
                report(['node' => 'empty', 'port' => 0]);
                continue;
            }
        }
        $nodes = $pool->getNodes();
        check(count($nodes) === 1 && $nodes[0]->host === '127.0.0.1', 'expected one loopback provider');
        $port = $nodes[0]->port;
        if ($phase === 'A') {
            $portA = $port;
        }
        check(($port === $portA) === ($phase !== 'B'), "unexpected port for $phase");
        if ($phase === 'drain') {
            try {
                $client->quote(ORDER_ID, AMOUNT);
                throw new RuntimeException('unexpected quote from draining provider');
            } catch (RequestException $e) {
                // Hyperf's HTTP transporter discards non-200 responses.
                // The provider checks the actual status independently.
                check($e->getCode() === 0 && $e->getMessage() === 'Invalid response.', 'unexpected drain error');
                report(['node' => $phase, 'port' => $port, 'error' => $e::class, 'code' => $e->getCode()]);
                continue;
            }
        }
        $reply = $client->quote(ORDER_ID, AMOUNT);
        $expected = $phase === 'stale' ? 'A' : $phase;
        check($reply['node'] === $expected && $reply['id'] === ORDER_ID && $reply['amount'] === AMOUNT, "quote mismatch for $phase");
        report(['node' => $phase, 'port' => $port]);
    }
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
    } elseif ($mode === 'refresh') {
        refreshQuotes($container, $name);
    } else {
        check(in_array($mode, ['server', 'orders'], true) && in_array($argv[6], ['A', 'B', 'bad'], true)
            && preg_match('/^[a-zA-Z0-9_-]+$/D', $argv[7]) === 1, 'invalid mode, node or registration id');
        serve($container, $name, $argv[6], $argv[7], $mode === 'orders');
    }
});
