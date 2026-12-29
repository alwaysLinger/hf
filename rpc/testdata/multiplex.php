<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\NormalizerInterface;
use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Di\MethodDefinitionCollector;
use Hyperf\Di\MethodDefinitionCollectorInterface;
use Hyperf\Rpc\Context;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcMultiplex\Client;
use Hyperf\RpcMultiplex\ConfigProvider;
use Hyperf\RpcMultiplex\Listener\RegisterProtocolListener;
use Hyperf\Serializer\SimpleNormalizer;
use Multiplex\Contract\PackerInterface;
use Multiplex\Packer;
use Multiplex\Packet;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Rpc'=>'rpc', 'RpcClient'=>'rpc-client', 'LoadBalancer'=>'load-balancer', 'RpcMultiplex'=>'rpc-multiplex'] as $ns => $dir) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/$dir/src/");
}
$loader->addPsr4('Multiplex\\', getenv('M5_MULTIPLEX_SRC') . '/');
$loader->addPsr4('Multiplex\\Socket\\', getenv('M5_MULTIPLEX_SOCKET_SRC') . '/');

interface ExampleService
{
    public function echo(string $message): string;
    public function fail(): string;
    public function nested(): string;
    public function unknown(): string;
}

function check(bool $ok, string $why): void
{
    if (!$ok) {
        throw new RuntimeException($why);
    }
}

$port = (int) $argv[1];
Swoole\Coroutine\run(function () use ($port) {
    $container = new Container(new DefinitionSource((new ConfigProvider())()['dependencies']));
    ApplicationContext::setContainer($container);
    $container->set(ConfigInterface::class, new Config([
        'app_name' => 'fixture',
        'services' => ['consumers' => [[
            'name' => ExampleService::class,
            'nodes' => [['host' => '127.0.0.1', 'port' => $port]],
            'options' => ['client_count' => 1, 'heartbeat' => 1, 'recv_timeout' => 3],
        ]]],
    ]));
    $container->set(NormalizerInterface::class, new SimpleNormalizer());
    $container->set(MethodDefinitionCollectorInterface::class, new MethodDefinitionCollector());
    $container->get(RegisterProtocolListener::class)->process(new stdClass());

    // The socket consumes heartbeats internally. Observe the real unpacker before it does.
    $pong = new Swoole\Coroutine\Channel(1);
    $container->set(PackerInterface::class, new class($pong) extends Packer {
        public function __construct(private Swoole\Coroutine\Channel $pong) {}
        public function unpack(string $data): Packet
        {
            $packet = parent::unpack($data);
            if ($packet->isHeartbeat() && $packet->getBody() === 'pong') {
                $this->pong->push(true, 0.1);
            }
            return $packet;
        }
    });

    try {
        $client = new Client($container, ExampleService::class, 'multiplex.default');
        $ctx = $container->get(Context::class);
        $ctx->setData(['key' => 'value']);
        check($client->echo('hello') === 'hello', 'echo');
        check($ctx->getData() === ['key' => 'value', 'server' => 'go'], 'response context');
        check($pong->pop(4) === true, 'no heartbeat reply');
        foreach (['fail' => 404, 'nested' => -32603, 'unknown' => -32601] as $method => $code) {
            try {
                $client->$method();
                throw new RuntimeException("expected $method error");
            } catch (RequestException $e) {
                check($e->getCode() === $code, 'error code');
                if ($method === 'fail') {
                    check($e->getMessage() === 'Missing' && $e->getThrowable() === ['reason' => 'absent'], 'error payload');
                }
            }
        }
        echo "multiplex.default OK\n";
    } finally {
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
});
