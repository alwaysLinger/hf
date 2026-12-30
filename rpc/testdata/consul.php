<?php

declare(strict_types=1);

use Hyperf\Di\Container;
use Hyperf\LoadBalancer\Exception\NoNodesAvailableException;
use Hyperf\LoadBalancer\LoadBalancerManager;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\IdGenerator\IdGeneratorInterface;
use Hyperf\Rpc\IdGenerator\UniqidIdGenerator;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcClient\ServiceClient;
use Hyperf\ServiceGovernanceConsul\ConfigProvider;
use Swoole\Coroutine;

const REGISTRY = 'consul';
require __DIR__ . '/registry.php';

function consume(Container $container, string $name): void
{
    // Observe the generated JSON-RPC ids separately from the request context.
    $ids = new class extends UniqidIdGenerator {
        public array $values = [];

        public function generate(): string
        {
            return $this->values[] = parent::generate();
        }
    };
    $container->set(IdGeneratorInterface::class, $ids);
    $client = new ServiceClient($container, $name, PROTOCOL, ['service_interface' => PricingService::class]);
    $pool = $container->get(LoadBalancerManager::class)->getInstance($name, 'random');
    check($pool->isAutoRefresh(), 'registry refresh was not started');
    $context = $container->get(Context::class);
    // Keep a single ServiceClient throughout. Its own five-second refresh
    // must replace A with the empty set before the parent registers B.
    foreach (['A', 'empty', 'B'] as $node) {
        $deadline = hrtime(true) + 12_000_000_000;
        while (($pool->getNodes() === []) !== ($node === 'empty')) {
            check(hrtime(true) < $deadline, "timed out waiting for $node");
            Coroutine::sleep(0.025);
        }
        if ($node === 'empty') {
            try {
                $client->quote(ORDER_ID, AMOUNT);
                throw new RuntimeException('unexpected reply without a passing node');
            } catch (NoNodesAvailableException) {
                report(['node' => 'empty']);
                continue;
            }
        }
        $nodes = $pool->getNodes();
        check(count($nodes) === 1 && $nodes[0]->host === '127.0.0.1', 'expected one passing loopback provider');
        $ids->values = [];
        $context->setData(['request_id' => "php-$node-1"]);
        $reply = $client->quote(ORDER_ID, AMOUNT);
        check($reply['id'] === ORDER_ID && $reply['amount'] === AMOUNT && $reply['node'] === $node, 'quote mismatch');
        $context->setData(['request_id' => "php-$node-2"]);
        try {
            $client->quote('404', AMOUNT);
            throw new RuntimeException('expected missing order');
        } catch (RequestException $e) {
            check($e->getCode() === 404 && $e->getMessage() === 'Order missing', 'unexpected business error');
        }
        $report = ['node' => $node, 'port' => $nodes[0]->port];
        if ($node === 'A') {
            // The parent keeps A registered until we report this last call.
            $context->setData(['request_id' => 'php-A-drain']);
            try {
                $client->quote(ORDER_ID, AMOUNT);
                throw new RuntimeException('draining A accepted a new quote');
            } catch (RequestException $e) {
                check($e->getCode() === 0 && $e->getMessage() === 'Invalid response.', 'unexpected HTTP drain error');
                $report['drainError'] = $e::class;
                $report['drainCode'] = $e->getCode();
            }
        }
        report($report + ['ids' => $ids->values]);
    }
}

[, $mode, $origin, $name, $node] = $argv;
$id = $argv[5] ?? '';
check(($mode === 'client' && $node === 'A') || ($mode === 'server' && in_array($node, ['A', 'B', 'bad'], true)
    && preg_match('/^[a-zA-Z0-9_-]+$/D', $id) === 1), 'invalid mode, node or registration id');
runRegistry($origin, $name, (new ConfigProvider())(), [], static function (Container $container) use ($mode, $name, $node, $id) {
    if ($mode === 'client') {
        consume($container, $name);
    } else {
        serve($container, $name, $node, $id);
    }
});
