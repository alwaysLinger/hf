<?php

declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\NormalizerInterface;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Di\MethodDefinitionCollector;
use Hyperf\Di\MethodDefinitionCollectorInterface;
use Hyperf\Engine\Contract\Socket\SocketFactoryInterface;
use Hyperf\Engine\Socket\SocketFactory;
use Hyperf\JsonRpc\Listener\RegisterProtocolListener;
use Hyperf\Rpc\Context;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcClient\ServiceClient;
use Hyperf\Serializer\SimpleNormalizer;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Rpc' => 'rpc', 'RpcClient' => 'rpc-client', 'JsonRpc' => 'json-rpc', 'LoadBalancer' => 'load-balancer'] as $ns => $dir) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/$dir/src/");
}

interface ExampleService
{
    public function echo(string $value): string;
}

$port = (int) $argv[1];
Swoole\Coroutine\run(static function () use ($port) {
    $container = new Container(new DefinitionSource([]));
    ApplicationContext::setContainer($container);
    $container->set(SocketFactoryInterface::class, new SocketFactory());
    $container->set(NormalizerInterface::class, new SimpleNormalizer());
    $container->set(MethodDefinitionCollectorInterface::class, new MethodDefinitionCollector());
    $container->set(ConfigInterface::class, new Config([
        'app_name' => 'fixture',
        'services' => ['consumers' => [[
            'name' => ExampleService::class,
            'nodes' => [['host' => '127.0.0.1', 'port' => $port]],
            'options' => [
                'connect_timeout' => 1,
                'recv_timeout' => 2,
                'settings' => [
                    'open_length_check' => true,
                    'package_length_type' => 'N',
                    'package_length_offset' => 0,
                    'package_body_offset' => 4,
                ],
            ],
        ]]],
    ]));
    $container->get(RegisterProtocolListener::class)->process(new stdClass());

    // Keep one transporter in the same coroutine so the socket is reused.
    $client = new ServiceClient($container, ExampleService::class, 'jsonrpc-tcp-length-check');
    $context = $container->get(Context::class);
    $context->setData(['request_id' => 'first']);
    if ($client->echo('first') !== 'first') {
        throw new RuntimeException('lost in-flight reply');
    }
    foreach (['late-1', 'late-2'] as $id) {
        $context->setData(['request_id' => $id]);
        try {
            $client->echo($id);
            throw new RuntimeException("unexpected success for $id");
        } catch (RequestException $e) {
            if ($e->getCode() !== -32002 || $e->getMessage() !== 'Server draining' || $e->getThrowable() !== []) {
                throw $e;
            }
        }
    }
    echo "TCP drain OK\n";
});
