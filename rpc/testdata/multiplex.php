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
use Hyperf\Rpc\IdGenerator\IdGeneratorInterface;
use Hyperf\Rpc\IdGenerator\UniqidIdGenerator;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcMultiplex\Client;
use Hyperf\RpcMultiplex\ConfigProvider;
use Hyperf\RpcMultiplex\Listener\RegisterProtocolListener;
use Hyperf\Serializer\SimpleNormalizer;
use Multiplex\Contract\PackerInterface;
use Multiplex\Exception\RecvTimeoutException;
use Multiplex\Packer;
use Multiplex\Packet;
use Swoole\Coroutine;
use Swoole\Coroutine\Channel;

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
        // The socket catches receive-loop exceptions and closes the channel.
        // Preserve the failing assertion for the Go test as well.
        fwrite(STDERR, "multiplex: $why\n");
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
            'options' => ['client_count' => 1, 'retry_count' => 0, 'heartbeat' => 1, 'recv_timeout' => 5],
        ]]],
    ]));
    $container->set(NormalizerInterface::class, new SimpleNormalizer());
    $container->set(MethodDefinitionCollectorInterface::class, new MethodDefinitionCollector());
    $container->get(RegisterProtocolListener::class)->process(new stdClass());

    // Override the JSON ID for calls with an explicit request_id. The socket's
    // own integer channel generator is independent of the RPC ID.
    $ctx = $container->get(Context::class);
    $container->set(IdGeneratorInterface::class, new class($ctx) extends UniqidIdGenerator {
        public function __construct(private Context $context) {}
        public function generate(): string
        {
            return $this->context->get('request_id') ?? parent::generate();
        }
    });

    // Observe the upstream packer's input and output without changing frames.
    // The socket consumes heartbeats and discards replies to expired channels.
    $events = new Channel(2);
    $packer = new class($events) extends Packer {
        public array $pending = [];
        public array $reply = [];
        public bool $watchPing = false;
        private bool $pingSent = false;
        public function __construct(private Channel $events) {}
        public function pack(Packet $packet): string
        {
            $channel = $packet->getId();
            if ($packet->isHeartbeat()) {
                $this->pingSent = $this->watchPing && $packet->getBody() === 'ping';
            } else {
                $request = json_decode($packet->getBody(), true, flags: JSON_THROW_ON_ERROR);
                check($channel > 0 && !isset($this->pending[$channel]), 'invalid or reused channel');
                check(is_string($request['id']) && $request['id'] !== '', 'expected string ID');
                $this->pending[$channel] = $request['id'];
            }
            return parent::pack($packet);
        }

        public function unpack(string $data): Packet
        {
            $packet = parent::unpack($data);
            $channel = $packet->getId();
            if ($packet->isHeartbeat()) {
                check($channel === 0 && $packet->getBody() === 'pong', 'invalid heartbeat');
                if ($this->pingSent) {
                    $this->watchPing = $this->pingSent = false;
                    $this->events->push('pong');
                }
            } else {
                $this->reply = json_decode($packet->getBody(), true, flags: JSON_THROW_ON_ERROR);
                check(isset($this->pending[$channel]) && $this->pending[$channel] === $this->reply['id'], 'channel / ID mismatch');
                unset($this->pending[$channel]);
                if (($this->reply['result'] ?? null) === '迟到回复') {
                    $this->events->push('late');
                }
            }
            return $packet;
        }
    };
    $container->set(PackerInterface::class, $packer);

    try {
        $client = new Client($container, ExampleService::class, 'multiplex.default');
        $ctx->setData(['trace' => 'late']);
        try {
            $client->echo('迟到回复');
            throw new RuntimeException('expected receive timeout');
        } catch (RecvTimeoutException) {
            check($ctx->getData() === ['trace' => 'late'], 'timeout changed context');
        }

        $slow = new Channel(1);
        Coroutine::create(function () use ($client, $ctx, $slow) {
            try {
                $ctx->setData(['trace' => 'slow', 'request_id' => '9007199254740993']);
                $slow->push([$client->echo('慢请求'), $ctx->getData()]);
            } catch (Throwable $e) {
                $slow->push($e);
            }
        });
        // Go releases the expired call only once the slow handler has entered.
        check($events->pop(3) === 'late', 'late reply not observed');
        check($ctx->getData() === ['trace' => 'late'], 'coroutine context leaked');
        $ctx->setData(['trace' => 'fast', 'request_id' => '9007199254740995']);
        check($client->echo('快请求') === '快请求', 'fast reply');
        check($ctx->getData() === ['server' => 'go', 'trace' => 'fast'], 'fast response context');
        check($packer->reply['context'] === $ctx->getData(), 'success frame context');
        $packer->watchPing = true;
        check($events->pop(3) === 'pong', 'no automatic heartbeat reply');
        check(array_values($packer->pending) === ['9007199254740993'] && $slow->isEmpty(), 'slow call not in flight');

        $ctx->setData(['trace' => 'demo-1', 'extra' => 'omit']);
        foreach (['fail' => 404, 'nested' => -32603, 'unknown' => -32601] as $method => $code) {
            try {
                $client->$method();
                throw new RuntimeException("expected $method error");
            } catch (RequestException $e) {
                check($e->getCode() === $code, 'error code');
                check($ctx->getData() === ['trace' => 'demo-1', 'extra' => 'omit'], 'exception changed client context');
                if ($method === 'fail') {
                    check($e->getMessage() === 'Missing' && $e->getThrowable() === ['reason' => 'absent'], 'error payload');
                    check($packer->reply['context'] === ['trace' => 'demo-1'], 'filtered business error context');
                } else {
                    check($e->getMessage() === ($method === 'nested' ? 'Invalid response' : 'Method not found'), 'protocol error message');
                    check($packer->reply['context'] === [] && $e->getThrowable() === [], 'unexpected error metadata');
                }
            }
        }
        $ctx->setData(['trace' => 'recovery']);
        check($client->echo('已恢复') === '已恢复', 'recovery after error');
        check($ctx->getData() === ['server' => 'go', 'trace' => 'recovery'], 'recovery context');

        // Recovery starts the drain on Go while the slow echo is still pending.
        $drain = ['trace' => 'drain', 'request_id' => 'late-after-drain'];
        $ctx->setData($drain);
        try {
            $client->echo('摘流后');
            throw new RuntimeException('expected drain error');
        } catch (RequestException $e) {
            check($e->getCode() === -32002 && $e->getMessage() === 'Server draining', 'drain exception');
            check($packer->reply['id'] === $drain['request_id'] && $packer->reply['context'] === [], 'drain frame');
            check($packer->reply['error']['data'] === [] && $e->getThrowable() === [], 'drain error data');
            check($ctx->getData() === $drain, 'drain error changed client context');
        }
        $packer->watchPing = true;
        check($events->pop(3) === 'pong', 'missing heartbeat during drain');
        check(array_values($packer->pending) === ['9007199254740993'] && $slow->isEmpty(), 'slow call ended before drain');
        fwrite(STDOUT, "drain rejected\n");
        fflush(STDOUT);
        $result = $slow->pop(3);
        if ($result instanceof Throwable) {
            throw $result;
        }
        check($result === ['慢请求', ['server' => 'go', 'trace' => 'slow']], 'wrong slow reply');
        check($ctx->getData() === $drain, 'slow reply changed caller context');
        check($packer->pending === [], 'requests still pending');
        echo "multiplex.default concurrent OK\n";
    } finally {
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
});
