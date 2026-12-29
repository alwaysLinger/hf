<?php

declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Context\RequestContext;
use Hyperf\Context\ResponseContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\NormalizerInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Di\MethodDefinitionCollector;
use Hyperf\Di\MethodDefinitionCollectorInterface;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Hyperf\Framework\Event\BootApplication;
use Hyperf\Guzzle\ClientFactory;
use Hyperf\JsonRpc\HttpServer;
use Hyperf\Rpc\Context;
use Hyperf\RpcServer\Annotation\RpcService;
use Hyperf\Serializer\SimpleNormalizer;
use Hyperf\ServiceGovernance\DriverManager;
use Hyperf\ServiceGovernance\ServiceManager;
use Psr\EventDispatcher\EventDispatcherInterface;
use Psr\Log\NullLogger;
use Swoole\Coroutine;
use Swoole\Coroutine\Http\Server;

const BASE_PATH = __DIR__;
const ORDER_ID = '18446744073709551615';
const AMOUNT = '1234567890123456.7890';
const PROTOCOL = 'jsonrpc-http';

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
require getenv('HF_RPC_VENDOR') . '/autoload.php';
foreach ([REGISTRY, 'guzzle', 'json-rpc', 'load-balancer', 'rpc', 'rpc-client', 'rpc-server',
    'service-governance', 'service-governance-' . REGISTRY] as $package) {
    $namespace = str_replace(' ', '', ucwords(str_replace('-', ' ', $package)));
    $loader->addPsr4("Hyperf\\$namespace\\", "$home/hyperf/src/$package/src/");
}

function check(bool $ok, string $message): void
{
    if (!$ok) {
        throw new RuntimeException($message);
    }
}

function report(array $data): void
{
    echo json_encode($data, JSON_THROW_ON_ERROR), PHP_EOL;
    fflush(STDOUT);
}

function runRegistry(string $origin, string $name, array $provider, array $options, Closure $task): void
{
    check(preg_match('~^http://127\.0\.0\.1:[1-9][0-9]{0,4}$~D', $origin) === 1
        && parse_url($origin, PHP_URL_PORT) !== false, 'expected loopback registry origin');
    Swoole\Coroutine\run(static function () use ($origin, $name, $provider, $options, $task) {
        $container = bootstrap($origin, $name, $provider, $options);
        try {
            $task($container);
        } finally {
            // Stop both the client's periodic refresh and any provider heartbeat.
            CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
        }
    });
}

function bootstrap(string $origin, string $name, array $provider, array $options): Container
{
    // Bind the same provider factories and listeners as an application, without
    // installing packages in the historical PHP runtime or scanning a project.
    $rpc = (new Hyperf\JsonRpc\ConfigProvider())();
    $errors = (new Hyperf\ExceptionHandler\ConfigProvider())();
    $container = new Container(new DefinitionSource($rpc['dependencies'] + $provider['dependencies']
        + $errors['dependencies'] + [
            NormalizerInterface::class => SimpleNormalizer::class,
            MethodDefinitionCollectorInterface::class => MethodDefinitionCollector::class,
        ]));
    ApplicationContext::setContainer($container);
    $container->set(StdoutLoggerInterface::class, new class extends NullLogger implements StdoutLoggerInterface {});
    // Use Hyperf's HTTP factory for both Consul and JSON-RPC. Neither should
    // follow redirects or inherit a CI runner's proxy for loopback traffic.
    $container->set(ClientFactory::class, new class($container) extends ClientFactory {
        public function create(array $options = []): GuzzleHttp\Client
        {
            return parent::create(['allow_redirects' => false, 'proxy' => ''] + $options + ['timeout' => 3]);
        }
    });
    $container->set(ConfigInterface::class, new Config([
        'app_name' => 'pricing',
        'services' => [
            'drivers' => [REGISTRY => ['uri' => $origin] + $options],
            'consumers' => [[
                'name' => $name,
                'registry' => ['protocol' => REGISTRY, 'address' => $origin],
                'options' => ['recv_timeout' => 2, 'connect_timeout' => 1],
            ]],
        ],
    ]));
    $listeners = new ListenerProvider();
    $events = new EventDispatcher($listeners);
    $container->set(EventDispatcherInterface::class, $events);
    foreach (array_merge($rpc['listeners'], $provider['listeners']) as $type) {
        $listener = $container->get($type);
        foreach ($listener->listen() as $event) {
            $listeners->on($event, [$listener, 'process']);
        }
    }
    $events->dispatch(new BootApplication());
    return $container;
}

interface PricingService
{
    public function quote(string $id, string $amount): array;
}

#[RpcService(name: PricingService::class, publishTo: REGISTRY)]
class Pricing implements PricingService
{
    public array $ids = [];

    public function __construct(protected string $node, private Context $context) {}

    public function quote(string $id, string $amount): array
    {
        $requestID = RequestContext::get()->getAttribute('request_id');
        $this->ids[] = $requestID;
        check($this->context->get('request_id') === $requestID, 'request identifiers disagree');
        check($amount === AMOUNT && ($id === ORDER_ID || $id === '404'), 'unexpected request parameters');
        if ($id === '404') {
            throw new DomainException('Order missing', 404);
        }
        return ['id' => $id, 'amount' => $amount, 'node' => $this->node];
    }
}

#[RpcService(name: PricingService::class, publishTo: REGISTRY)]
final class OrderPricing extends Pricing
{
    public array $calls = [];

    public function quote(string $id, string $amount): array
    {
        return $this->handle(__FUNCTION__, $id, $amount);
    }

    public function reserve(string $id, string $amount): array
    {
        return $this->handle(__FUNCTION__, $id, $amount);
    }

    private function handle(string $action, string $id, string $amount): array
    {
        $request = RequestContext::get();
        $method = $request->getUri()->getPath();
        check($method === "/pricing/$action", 'unexpected method dispatch');
        $this->calls[] = ['id' => $request->getAttribute('request_id'), 'method' => $method, 'at' => hrtime(true)];
        $result = parent::quote($id, $amount);
        if ($this->node === 'A' && $request->getHeaderLine('X-Fixture-Fail') === '1') {
            // Fail after the real handler has received and checked the order.
            ResponseContext::get()->setStatus(503);
            return [];
        }
        return $result;
    }
}

function serve(Container $container, string $name, string $node, string $id, bool $orders = false): void
{
    $class = $orders ? OrderPricing::class : Pricing::class;
    $pricing = new $class($node, $container->get(Context::class));
    $container->set($class, $pricing);
    $attr = (new ReflectionClass($class))->getAttributes(RpcService::class)[0];
    $attr->newInstance()->collectClass($class);
    $kernel = $container->get(HttpServer::class);
    $kernel->initCoreMiddleware(PROTOCOL);
    CoordinatorManager::until(Constants::WORKER_START)->resume();
    $server = new Server('127.0.0.1', 0);
    $posts = 0;
    $server->handle('/', static function ($req, $res) use ($kernel, $node, &$posts) {
        if ($req->server['request_method'] === 'POST') {
            ++$posts;
        } elseif ($node === 'bad') {
            // TCP is listening while the HTTP health check fails.
            $res->status(503);
            $res->end();
            return;
        }
        $kernel->onRequest($req, $res);
    });
    // The route registration event populates ServiceManager. The parent owns
    // deregistration even when a provider is killed before it reports readiness.
    $metadata = $container->get(ServiceManager::class)->all()[$name]['/pricing/quote'][PROTOCOL];
    $metadata['id'] = $id;
    $driver = $container->get(DriverManager::class)->get($metadata['publishTo']);
    $driver->register($name, '127.0.0.1', $server->port, $metadata);
    report(['port' => $server->port]);
    Coroutine::create(static function () use ($server) {
        stream_set_blocking(STDIN, false);
        while (!feof(STDIN) && fgets(STDIN) !== "quit\n") {
            Coroutine::sleep(0.02);
        }
        $server->shutdown();
    });
    $server->start();
    check($posts === count($pricing->ids), 'POST did not reach the RPC handler');
    $received = $orders ? ['calls' => $pricing->calls] : ['ids' => $pricing->ids];
    report(['node' => $node, 'port' => $server->port] + $received);
}
