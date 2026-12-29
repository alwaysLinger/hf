<?php

declare(strict_types=1);

use Composer\InstalledVersions;
use ExternalTask\Caller;
use Hyperf\Context\ApplicationContext;
use Hyperf\Di\Annotation\AspectCollector;
use Hyperf\Di\Aop\AspectManager;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use WeavingDemo\AuditAspect;
use WeavingDemo\PolicyAspect;
use WeavingDemo\Target;

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('WeavingDemo\\', BASE_PATH . '/app/');
$loader->addPsr4('ExternalTask\\', BASE_PATH . '/caller/');
if (ltrim(InstalledVersions::getPrettyVersion('hyperf/di'), 'v') !== '3.2.9') {
    throw new RuntimeException('Expected hyperf/di v3.2.9');
}
ClassLoader::init();
$container = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($container);
$shared = $container->get(Target::class);
$loaded = (new ReflectionClass($shared))->getFileName();
$proxy = BASE_PATH . '/runtime/container/proxy/WeavingDemo_Target.proxy.php';
if ($loaded !== $proxy
    || substr_count(file_get_contents($proxy), 'self::__proxyCall(') !== 1
    || !str_contains(file_get_contents($proxy), 'return $this->Step($failure);')) {
    throw new RuntimeException('Hyperf did not load the expected proxy with the self call intact');
}

$rows = [];
foreach (['container' => $shared, 'new' => new Target()] as $owner => $target) {
    $external = new Caller($target);
    $job = static function (?RuntimeException $failure) use ($target): string {
        $queue = new SplQueue();
        $queue->enqueue($target->Step(...));
        $target->trace[] = 'job';
        return ($queue->dequeue())($failure);
    };
    foreach ([
        'direct' => $target->Step(...),
        'self' => $target->Outer(...),
        'external' => $external->invoke(...),
        'job' => $job,
    ] as $name => $route) {
        foreach (['ok' => null, 'throw' => new RuntimeException('abort')] as $state => $failure) {
            $target->trace = [];
            $result = $thrown = null;
            try {
                $result = $route($failure);
            } catch (RuntimeException $error) {
                $thrown = $error === $failure ? 'same_exception' : 'other_exception';
            }
            $rows[] = [
                'case' => $owner . '_' . $name . '_' . $state,
                'value' => ['trace' => $target->trace, 'result' => $result, 'throw' => $thrown],
            ];
        }
    }
}
if (AspectCollector::getPriority(AuditAspect::class) !== 10
    || AspectCollector::getPriority(PolicyAspect::class) !== 100
    || AspectManager::get(Target::class, 'Step') !== [PolicyAspect::class, AuditAspect::class]) {
    throw new RuntimeException('Unexpected Hyperf aspect priorities or execution order');
}
echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
