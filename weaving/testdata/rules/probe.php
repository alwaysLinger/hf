<?php

declare(strict_types=1);

use Composer\InstalledVersions;
use Hyperf\Context\ApplicationContext;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use M20Aop\Reader;

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('M20Aop\\', BASE_PATH . '/app/');
if (ltrim(InstalledVersions::getPrettyVersion('hyperf/di'), 'v') !== '3.2.9') {
    throw new RuntimeException('Expected hyperf/di 3.2.9');
}
ClassLoader::init();
$container = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($container);
$reader = $container->get(Reader::class);
if ((new ReflectionClass($reader))->getFileName() !== BASE_PATH . '/runtime/container/proxy/M20Aop_Reader.proxy.php') {
    throw new RuntimeException('Reader proxy was not generated');
}
$rows = [];
foreach (json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR) as [$method, $key]) {
    $reader->steps = [];
    $value = $error = '';
    try {
        $value = match ($method) {
            'ReadOne' => $reader->ReadOne($key),
            'ReadThrough' => $reader->ReadThrough($key),
            'Status' => $reader->Status($key),
        };
    } catch (RuntimeException $e) {
        $error = $e->getMessage();
    }
    $rows[] = ['Value' => $value, 'Error' => $error, 'Steps' => $reader->steps];
}
echo json_encode($rows, JSON_THROW_ON_ERROR);
