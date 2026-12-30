<?php

declare(strict_types=1);

use Hyperf\AsyncQueue\Driver\DriverFactory;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Crontab\CrontabManager;
use Hyperf\Crontab\Listener\CrontabRegisterListener;
use Hyperf\Di\Aop\AspectManager;
use Hyperf\Di\Aop\ProceedingJoinPoint;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use Hyperf\Framework\ApplicationFactory;
use Hyperf\HttpServer\MiddlewareManager;
use Hyperf\HttpServer\Router\DispatcherFactory;
use Hyperf\RateLimit\Aspect\RateLimitAnnotationAspect;
use Hyperf\Rpc\PathGenerator\PathGenerator;
use Hyperf\RpcServer\Router\DispatcherFactory as RpcRoutes;
use Hyperf\Validation\Middleware\ValidationMiddleware;
use Hyperf\Validation\Request\FormRequest;
use Probe\Orders;
use Probe\Quota;
use Probe\Reader;
use Psr\EventDispatcher\EventDispatcherInterface;
use Symfony\Component\Console\Tester\CommandTester;

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('Probe\\', BASE_PATH . '/app');
// Load optional components from the same checked source as the skeleton.
foreach (['async-queue', 'circuit-breaker', 'crontab', 'rate-limit', 'rpc', 'rpc-server', 'validation'] as $package) {
    $file = getenv('HYPERF_PHP_HOME') . '/hyperf/src/' . $package . '/composer.json';
    foreach (json_decode(file_get_contents($file), true, flags: JSON_THROW_ON_ERROR)['autoload']['psr-4'] as $ns => $path) {
        $loader->addPsr4($ns, dirname($file) . '/' . $path);
    }
}
// The locked skeleton lacks hyperf/token-bucket. Satisfy the handler's
// concrete return type only inside this process. Never shadow a real vendor.
$bucket = bandwidthThrottle\tokenBucket\TokenBucket::class;
if (class_exists($bucket) || !class_alias(Probe\Counter::class, $bucket)) {
    throw new RuntimeException('Expected the isolated rate-limit counter');
}
ClassLoader::init();
$container = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($container);

function outcome(callable $fn): mixed
{
    try {
        return $fn();
    } catch (RuntimeException|Hyperf\Di\Exception\Exception $error) {
        return [$error::class, $error->getMessage()];
    }
}

$o = $container->get(Orders::class);
$result['di'] = isset($o->config) && $o->config === $container->get(ConfigInterface::class);
$routes = (new DispatcherFactory())->getDispatcher('http');
$route = $routes->dispatch('GET', '/demo/42');
$result['http'] = [
    'match' => $route[0],
    'response' => isset($route[1]) ? $o->{$route[1]->callback[1]}($route[2]['id']) : null,
    'middleware' => MiddlewareManager::sortMiddlewares(MiddlewareManager::get('http', '/demo/{id}', 'GET')),
    'missing' => $routes->dispatch('GET', '/absent')[0],
];

$events = $container->get(EventDispatcherInterface::class);
$events->dispatch(new stdClass());
$result['event'] = $o->events;
$cli = (new ApplicationFactory())($container);
$result['command'] = null;
if ($cli->has('demo:ping')) {
    $tester = new CommandTester($cli->find('demo:ping'));
    $result['command'] = [$tester->execute([]), $tester->getDisplay()];
}

$container->get(CrontabRegisterListener::class)->process(new Hyperf\Framework\Event\BootApplication());
$cron = $container->get(CrontabManager::class);
$due = $cron->parse();
$result['crontab'] = [array_keys($cron->getCrontabs()), count($due), isset($due[0]) ? $o->{$due[0]->getCallback()[1]}() : null];
$rpc = (new RpcRoutes($events, new PathGenerator()))->getDispatcher('jsonrpc-http');
$match = $rpc->dispatch('POST', '/quote/price');
$result['rpc'] = null;
if (isset($match[1])) {
    [$class, $method] = $match[1]->callback;
    $result['rpc'] = [$class, $method, $container->get($class)->$method(21)];
}

// Exercise scene selection, without building a translation or validation service.
$middleware = new class($container) extends ValidationMiddleware {
    public function select(FormRequest $form, string $argument): ?string
    {
        $this->handleSceneAnnotation($form, Orders::class, 'show', $argument);
        return $form->getScene();
    }
};
$form = new class($container) extends FormRequest {
    protected array $scenes = ['edit' => ['amount']];

    public function rules(): array
    {
        return ['id' => 'required', 'amount' => 'integer'];
    }

    public function fields(): array
    {
        return array_keys($this->getRules());
    }
};
$result['validation'] = [$middleware->select($form, 'other'), $middleware->select($form, 'form'), $form->fields()];

$quota = $container->get(Quota::class);
$limit = $container->get(RateLimitAnnotationAspect::class);
$point = new ProceedingJoinPoint($quota->quote(...), Quota::class, 'quote', []);
$policy = $limit->getWeightingAnnotation($limit->getAnnotations($point));
$result['rate-limit'] = [$policy->capacity, $policy->consume];
$attempt = static function () use ($quota) {
    try {
        return $quota->quote();
    } catch (Hyperf\RateLimit\Exception\RateLimitException $error) {
        return $error->getCode();
    }
};
$result['rate-limit-counter'] = [$attempt(), $attempt(), $quota->calls];

$result['cache'] = [$o->cached(42), $o->cached(42), $o->reads];
$result['retry'] = [outcome($o->retried(...)), $o->attempts];
$result['circuit-breaker'] = [outcome($o->fragile(...)), outcome($o->fragile(...)), $o->failures];

$o->send(42);
$jobs = $container->get(DriverFactory::class)->get('demo')->jobs;
$result['async-queue'] = ['pushed' => count($jobs), 'before' => $o->sent];
foreach ($jobs as [$job, $delay]) {
    $result['async-queue']['job'] = [$job->method, $job->params, $delay, $job->maxAttempts];
    $job->handle();
}
$result['async-queue']['after'] = $o->sent;

$reader = $container->get(Reader::class);
$result['proxy_files'] = array_map('basename', glob(BASE_PATH . '/runtime/container/proxy/*.proxy.php'));
$result['proxy'] = (new ReflectionClass($reader))->getFileName() === BASE_PATH . '/runtime/container/proxy/Probe_Reader.proxy.php';
foreach (['read:ok', 'status:ok', 'through:ok', 'read:stop', 'read:twice', 'read:fail'] as $case) {
    [$method, $key] = explode(':', $case);
    $reader->trace = [];
    $result['aop'][$case] = [outcome(fn () => $reader->{$method}($key)), $reader->trace];
}

$result['chain'] = AspectManager::get(Reader::class, 'read');
$values = [];
Swoole\Coroutine\run(function () use (&$values, $reader) {
    foreach (['a', 'b'] as $key) {
        Swoole\Coroutine::create(function () use (&$values, $reader, $key) {
            $values[$key] = $reader->read($key);
        });
    }
});
ksort($values);
$result['concurrent'] = $values;
$reader->trace = [];
Swoole\Coroutine\run(function () use (&$result, $reader) {
    $cid = Swoole\Coroutine::create(function () use (&$result, $reader) {
        $result['cancel'] = [$reader->read('cancel'), $reader->trace];
    });
    Swoole\Coroutine::cancel($cid);
});

// Manually add a second controller declaration to test conflict detection.
(new Hyperf\HttpServer\Annotation\AutoController())->collectClass(Orders::class);
try {
    new DispatcherFactory();
    $result['conflict'] = false;
} catch (Hyperf\Di\Exception\ConflictAnnotationException) {
    $result['conflict'] = true;
}

// Recollect a copy of the declared rule with a conflicting priority, after all calls.
$rules = (new ReflectionClass(Probe\Audit::class))->getAttributes(Hyperf\Di\Annotation\Aspect::class);
$result['priority-conflict'] = null;
if ($rules) {
    $copy = $rules[0]->newInstance();
    $copy->priority = 10;
    try {
        $copy->collectClass(Probe\Audit::class);
    } catch (InvalidArgumentException $e) {
        $result['priority-conflict'] = $e->getMessage();
    }
}

echo json_encode($result, JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR), PHP_EOL;
