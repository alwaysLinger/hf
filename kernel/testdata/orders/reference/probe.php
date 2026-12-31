<?php

declare(strict_types=1);

namespace M20Reference;

use Composer\InstalledVersions;
use Hyperf\Config\ProviderConfig;
use Hyperf\Context\ApplicationContext;
use Hyperf\Context\Context;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use ReflectionClass;
use RuntimeException;
use Swoole\Coroutine;
use Swoole\Coroutine\Channel;

interface Store
{
    public function trace(): Trace;
}

final class Trace {}

final class Primary implements Store
{
    public function __construct(private Trace $trace) {}
    public function trace(): Trace { return $this->trace; }
}

final class FirstProvider
{
    public function __invoke(): array
    {
        return [
            'm20' => ['orders' => ['label' => 'first', 'steps' => ['a'], 'nested' => ['x' => 1]]],
            'annotations' => ['scan' => ['paths' => [BASE_PATH . '/app']]],
            'dependencies' => [Store::class => Primary::class],
        ];
    }
}

final class SecondProvider
{
    public function __invoke(): array
    {
        return [
            'm20' => ['orders' => ['label' => 'second', 'steps' => ['b'], 'nested' => ['y' => 2]]],
        ];
    }
}

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('M20Reference\\', BASE_PATH . '/app/');
foreach (['di', 'context', 'config'] as $package) {
    if (ltrim(InstalledVersions::getPrettyVersion('hyperf/' . $package), 'v') !== '3.2.9') {
        throw new RuntimeException("Expected hyperf/$package 3.2.9");
    }
}

// Register the fixture packages in the temporary project's copy of composer.lock.
$path = BASE_PATH . '/composer.lock';
$original = file_get_contents($path);
$lock = json_decode($original, true, flags: JSON_THROW_ON_ERROR);
foreach (['first' => FirstProvider::class, 'second' => SecondProvider::class] as $name => $provider) {
    $lock['packages'][] = ['name' => "m20/$name", 'version' => '1.0.0', 'extra' => ['hyperf' => ['config' => $provider]]];
}
try {
    file_put_contents($path, json_encode($lock, JSON_THROW_ON_ERROR));
    $result['config'] = ProviderConfig::load()['m20']['orders'];
} finally {
    file_put_contents($path, $original);
}

ClassLoader::init();
$c = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($c);
$reader = $c->get(Reader::class);
if ((new ReflectionClass($reader))->getFileName() !== BASE_PATH . '/runtime/container/proxy/M20Reference_Reader.proxy.php') {
    throw new RuntimeException('Reader injection proxy was not generated');
}
$result['di'] = [
    $reader->repo === $c->get(Store::class),
    $reader->impl === $c->get(Primary::class),
    $reader->repo !== $reader->impl,
    $reader->repo->trace() === $reader->impl->trace(),
];

Coroutine\run(static function () use (&$result) {
    $parent = Coroutine::getCid();
    Context::set('tenant', 'acme');
    Context::set('secret', 'parent-only');
    $done = new Channel(2);
    foreach (['one', 'two'] as $index => $suffix) {
        Coroutine::create(static function () use ($parent, $index, $suffix, $done) {
            Context::copy($parent, ['tenant']);
            if (Context::has('secret')) {
                throw new RuntimeException('Child inherited secret');
            }
            Context::getOrSet('order', static fn () => Context::get('tenant') . ':' . $suffix);
            Context::set('tenant', $suffix);
            Coroutine::sleep(0.001);
            $value = Context::getOrSet('order', static fn () => throw new RuntimeException('Child recomputed order'));
            $done->push([$index, $value]);
        });
    }
    $children = [];
    for ($i = 0; $i < 2; ++$i) {
        [$index, $value] = $done->pop();
        $children[$index] = $value;
    }
    if (Context::has('order') || Context::get('secret') !== 'parent-only' || Context::get('tenant') !== 'acme') {
        throw new RuntimeException('Child changed parent context');
    }
    ksort($children);
    $result['children'] = $children;
    $result['parent'] = Context::get('tenant');
});

echo json_encode($result, JSON_THROW_ON_ERROR), PHP_EOL;
