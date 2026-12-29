<?php
declare(strict_types=1);

use Hyperf\Config\ProviderConfig;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ApplicationInterface;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSourceFactory;
use Probe\Order\Shop;
use Probe\Order\ShopFactory;
use Probe\Region\BootListener;
use Probe\Region\OrderPaid;
use Psr\EventDispatcher\EventDispatcherInterface;

define('BASE_PATH', __DIR__);
$loader = require $argv[1];

// The host supplies Hyperf. Mount only the two local path packages' PSR-4
// roots on its Composer loader. Hyperf discovers the providers by itself.
foreach (glob(BASE_PATH . '/packages/*/composer.json') as $manifest) {
    $package = json_decode(file_get_contents($manifest), true, flags: JSON_THROW_ON_ERROR);
    foreach ($package['autoload']['psr-4'] as $prefix => $path) {
        $loader->addPsr4($prefix, dirname($manifest) . '/' . $path);
    }
}
$providers = ProviderConfig::load();
$container = ApplicationContext::setContainer(new Container((new DefinitionSourceFactory())()));
$container->get(ApplicationInterface::class); // ApplicationFactory dispatches BootApplication
$boot = $container->get(BootListener::class)->seen;
$before = ShopFactory::$calls;
$first = $container->get(Shop::class);
$second = $container->get(Shop::class);
$after = ShopFactory::$calls;
if ($first->settings !== $providers['shop'] || ($boot[0] ?? null) !== $first->settings) {
    throw new LogicException('Provider, boot listener and shop disagree on settings');
}
$paid = $container->get(EventDispatcherInterface::class)->dispatch(new OrderPaid());
if ($paid->trace !== ['interface', 'parent']) {
    throw new LogicException('Unexpected listener order ' . json_encode($paid->trace, JSON_THROW_ON_ERROR));
}
echo json_encode([
    'shop' => $first->settings,
    'boot' => count($boot),
    'before' => $before,
    'after' => $after,
    'same' => $first === $second,
], JSON_THROW_ON_ERROR), PHP_EOL;
