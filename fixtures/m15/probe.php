<?php

declare(strict_types=1);

namespace M15;

use Composer\InstalledVersions;
use Hyperf\Config\ProviderConfig;
use Hyperf\Context\ApplicationContext;
use Hyperf\Context\Context;
use Hyperf\Di\Aop\AspectManager;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use Hyperf\Di\Exception\Exception as DiException;
use ReflectionClass;
use RuntimeException;
use Swoole\Coroutine;

function check(bool $condition, string $case): void
{
    if (!$condition) {
        throw new RuntimeException('Mismatch: ' . $case);
    }
}

interface Store
{
    public function read(string $key): string;
}

final class Primary implements Store
{
    public function read(string $key): string { return 'primary-' . $key; }
}

final class Backup implements Store
{
    public function read(string $key): string { return 'backup-' . $key; }
}

final class Trace
{
    public array $steps = [];
}

// Use actual Composer metadata lookup with two synthetic packages in a disposable lockfile.
define('BASE_PATH', __DIR__);
$lock = json_decode(file_get_contents('composer.lock'), true, flags: JSON_THROW_ON_ERROR);
foreach (['first' => FirstProvider::class, 'second' => SecondProvider::class] as $name => $class) {
    $lock['packages'][] = ['name' => "m15/$name", 'version' => '1.0.0', 'extra' => ['hyperf' => ['config' => $class]]];
}
file_put_contents('composer.lock', json_encode($lock, JSON_THROW_ON_ERROR));
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('M15\\', [BASE_PATH . '/app/', BASE_PATH . '/component/']);
foreach (['di', 'config', 'context'] as $package) {
    check(ltrim(InstalledVersions::getPrettyVersion('hyperf/' . $package), 'v') === '3.2.9', $package);
}
printf("Hyperf 3.2.9 / PHP %s / Swoole %s\n", PHP_VERSION, SWOOLE_VERSION);

$config = ProviderConfig::load();
check($config['m15'] === ['steps' => ['first', 'second'], 'mode' => ['primary', 'backup']], 'recursive merge');
check($config['dependencies'][Store::class]->getDefinition() === Primary::class, 'priority');
check($config['dependencies']['m15.tie']->getDefinition() === Backup::class, 'tie');
check(ProviderConfig::load() === $config && FirstProvider::$calls === 1 && SecondProvider::$calls === 1, 'cache');
ProviderConfig::clear();
check(ProviderConfig::load()['m15'] === $config['m15'] && FirstProvider::$calls === 2 && SecondProvider::$calls === 2, 'reload');
echo "providers: lock discovery, recursive merge, cache and reload; higher priority wins, last on tie\n";

ClassLoader::init();
$container = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($container);
$reader = $container->get(Reader::class);
$fresh = $container->make(Reader::class);
check($reader === $container->get(Reader::class) && $fresh !== $reader, 'get and make');
check($reader->store instanceof Primary && $reader->store === $container->get(Store::class), 'interface');
check($fresh->store === $reader->store, 'shared dependency');
$newStore = $container->make(Store::class);
check($newStore instanceof Primary && $newStore !== $reader->store && $reader->store === $container->get(Store::class), 'make interface');
check($container->get(Primary::class) !== $reader->store, 'distinct resolution keys');
echo "DI: interface, get shared, make fresh, dependency shared; distinct interface and concrete keys\n";

check((new ReflectionClass($reader))->getFileName() === BASE_PATH . '/runtime/container/proxy/M15_Reader.proxy.php', 'generated proxy');
$trace = $container->get(Trace::class);
$full = ['policy.before', 'audit.before', 'body', 'audit.after', 'policy.after'];
check($reader->read('42') === 'primary-42' && $trace->steps === $full, 'normal');
check(AspectManager::get(Reader::class, 'read') === [Policy::class, Audit::class], 'aspect priority');
$trace->steps = [];
check($fresh->read('private') === 'denied' && $trace->steps === ['policy.before', 'policy.after'], 'denied');
$trace->steps = [];
$failure = new RuntimeException('planned');
try {
    $reader->read('42', $failure);
    throw new RuntimeException('Missing exception');
} catch (RuntimeException $e) {
    check($e === $failure && $trace->steps === $full, 'exception');
}
$trace->steps = [];
try {
    $reader->read('repeat');
    throw new RuntimeException('Second delegation succeeded');
} catch (DiException $e) {
    check($trace->steps === $full && str_contains($e->getMessage(), 'pipe'), 'second delegation');
}
echo "AOP: policy before audit, short circuit, same exception; generated proxy with injected trace, repeat rejected after body\n";

$values = [];
Coroutine\run(static function () use (&$values, $container) {
    foreach ([1, 2] as $i) {
        Coroutine::create(static function () use (&$values, $container, $i) {
            $values[$i][] = Context::getOrSet('m15', static fn () => $container->make(Reader::class));
            Coroutine::sleep(0.005);
            $values[$i][] = Context::getOrSet('m15', static fn () => $container->make(Reader::class));
        });
    }
});
check(count($values) === 2 && $values[1][0] === $values[1][1] && $values[2][0] === $values[2][1], 'context memoization');
check($values[1][0] !== $values[2][0] && $values[1][0]->store === $values[2][0]->store, 'context isolation');
echo "context: two coroutines, independent roots, shared dependency\n";
echo "M15 PHP parity passed\n";
