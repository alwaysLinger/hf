<?php
declare(strict_types=1);

namespace Probe\Order;

use Hyperf\Contract\ConfigInterface;
use Psr\Container\ContainerInterface;

final class ShopFactory
{
    public static int $calls = 0;

    public function __construct(private ConfigInterface $config) {}

    public function __invoke(ContainerInterface $container): Shop
    {
        ++self::$calls;
        if ($this->config !== $container->get(ConfigInterface::class)) {
            throw new \LogicException('Injected configuration was not shared');
        }
        return new Shop($this->config->get('shop'));
    }
}
