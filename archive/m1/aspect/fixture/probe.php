<?php

declare(strict_types=1);

use Composer\InstalledVersions;
use Hyperf\Context\ApplicationContext;
use Hyperf\Di\ClassLoader;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use LocalAspectProbe\Target;

define('BASE_PATH', __DIR__);
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('LocalAspectProbe\\', BASE_PATH . '/app/');
ClassLoader::init();
$container = new Container((new DefinitionSourceFactory())());
ApplicationContext::setContainer($container);
$subject = $container->get(Target::class);
$file = (new ReflectionClass($subject))->getFileName();
if (!str_starts_with($file, BASE_PATH . '/')) {
    throw new RuntimeException('Target class loaded from outside the isolated project');
}
$out = [
    'php' => PHP_VERSION,
    'di' => InstalledVersions::getPrettyVersion('hyperf/di'),
    'source_sha256' => hash_file('sha256', BASE_PATH . '/app/Target.php'),
    'loaded_from' => substr($file, strlen(BASE_PATH) + 1),
    'loaded_sha256' => hash_file('sha256', $file),
];
if (str_starts_with($out['loaded_from'], 'runtime/container/proxy/')) {
    copy($file, $argv[1]);
}
foreach (['container' => $subject, 'new_after_init' => new Target()] as $owner => $target) {
    foreach (['direct' => 'step', 'self' => 'outer'] as $route => $method) {
        foreach (['ok' => null, 'throw' => new RuntimeException('abort')] as $state => $failure) {
            $target->trace = [];
            $value = null;
            $thrown = null;
            try {
                $value = $target->$method($failure);
            } catch (RuntimeException $error) {
                $thrown = $error === $failure ? 'same_exception' : 'other_exception';
            }
            $out['cases'][$owner . '.' . $route . '.' . $state] = [
                'trace' => $target->trace,
                'result' => $value,
                'throw' => $thrown,
            ];
        }
    }
}
echo json_encode($out, JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES), "\n";
