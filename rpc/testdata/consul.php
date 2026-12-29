<?php

declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Context\RequestContext;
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
use Hyperf\LoadBalancer\Exception\NoNodesAvailableException;
use Hyperf\LoadBalancer\LoadBalancerManager;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\IdGenerator\IdGeneratorInterface;
use Hyperf\Rpc\IdGenerator\UniqidIdGenerator;
use Hyperf\RpcClient\Exception\RequestException;
use Hyperf\RpcClient\ServiceClient;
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
require getenv('HF_CONSUL_VENDOR') . '/autoload.php';
foreach (['consul', 'guzzle', 'json-rpc', 'load-balancer', 'rpc', 'rpc-client', 'rpc-server',
    'service-governance', 'service-governance-consul'] as $package) {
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

function bootstrap(string $origin, string $name): Container
{
    // Bind the same provider factories and listeners as an application, without
    // installing packages in the historical PHP runtime or scanning a project.
    $rpc = (new Hyperf\JsonRpc\ConfigProvider())();
    $consul = (new Hyperf\ServiceGovernanceConsul\ConfigProvider())();
    $errors = (new Hyperf\ExceptionHandler\ConfigProvider())();
    $container = new Container(new DefinitionSource($rpc['dependencies'] + $consul['dependencies']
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
            'drivers' => ['consul' => ['uri' => $origin]],
            'consumers' => [[
                'name' => $name,
                'registry' => ['protocol' => 'consul', 'address' => $origin],
                'options' => ['recv_timeout' => 2, 'connect_timeout' => 1],
            ]],
        ],
    ]));
    $listeners = new ListenerProvider();
    $events = new EventDispatcher($listeners);
    $container->set(EventDispatcherInterface::class, $events);
    foreach (array_merge($rpc['listeners'], $consul['listeners']) as $type) {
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
        report(['node' => $node, 'port' => $nodes[0]->port, 'ids' => $ids->values]);
    }
}

#[RpcService(name: PricingService::class, publishTo: 'consul')]
final class Pricing implements PricingService
{
    public array $ids = [];

    public function __construct(private string $node, private Context $context) {}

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

function serve(Container $container, string $name, string $node, string $id): void
{
    $pricing = new Pricing($node, $container->get(Context::class));
    $container->set(Pricing::class, $pricing);
    $attr = (new ReflectionClass(Pricing::class))->getAttributes(RpcService::class)[0];
    $attr->newInstance()->collectClass(Pricing::class);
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
    report(['node' => $node, 'port' => $server->port, 'ids' => $pricing->ids]);
}

[, $mode, $origin, $name, $node] = $argv;
check(preg_match('~^http://127\.0\.0\.1:[1-9][0-9]{0,4}$~D', $origin) === 1
    && parse_url($origin, PHP_URL_PORT) !== false, 'expected loopback Consul origin');
$id = $argv[5] ?? '';
check(($mode === 'client' && $node === 'A') || ($mode === 'server' && in_array($node, ['A', 'B', 'bad'], true)
    && preg_match('/^[a-zA-Z0-9_-]+$/D', $id) === 1), 'invalid mode, node or registration id');
Swoole\Coroutine\run(static function () use ($mode, $origin, $name, $node, $id) {
    $container = bootstrap($origin, $name);
    try {
        if ($mode === 'client') {
            consume($container, $name);
        } else {
            serve($container, $name, $node, $id);
        }
    } finally {
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
});
