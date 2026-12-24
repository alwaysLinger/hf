<?php

declare(strict_types=1);

namespace M19;

use Composer\InstalledVersions;
use Hyperf\Context\ApplicationContext;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use ReflectionClass;
use RuntimeException;

interface Store
{
    public function trace(): Trace;
}

final class Trace
{
    public array $steps = [];
}

final class Primary implements Store
{
    public function __construct(private Trace $trace) {}
    public function trace(): Trace { return $this->trace; }
}

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('M19\\', BASE_PATH . '/app/');
if (ltrim(InstalledVersions::getPrettyVersion('hyperf/di'), 'v') !== '3.2.9') {
    throw new RuntimeException('Expected hyperf/di 3.2.9');
}
ClassLoader::init();
$c = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($c);
$c->define(Store::class, Primary::class);
$input = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
$trace = $c->get(Trace::class);
$seen = new \SplObjectStorage();
$result = ['di' => [], 'aop' => []];
foreach ($input['di'] as [$op, $key]) {
    $id = match ($key) {
        'interface' => Store::class,
        'concrete' => Primary::class,
    };
    $root = match ($op) {
        'get' => $c->get($id),
        'make' => $c->make($id),
    };
    // Keep transient roots alive. Compare identity by order of observation.
    $seen[$root] ??= count($seen) + 1;
    $result['di'][] = ['id' => $seen[$root], 'shared' => $root->trace() === $trace];
}
$reader = $c->get(Reader::class);
if ((new ReflectionClass($reader))->getFileName() !== BASE_PATH . '/runtime/container/proxy/M19_Reader.proxy.php') {
    throw new RuntimeException('Reader proxy was not generated');
}
foreach ($input['aop'] as [$method, $key]) {
    $trace->steps = [];
    $value = match ($method) {
        'readOne' => $reader->readOne($key),
        'readAll' => $reader->readAll($key),
        'write' => $reader->write($key),
    };
    $result['aop'][] = ['value' => $value, 'steps' => $trace->steps];
}
echo json_encode($result, JSON_THROW_ON_ERROR);
