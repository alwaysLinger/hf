<?php
declare(strict_types=1);

namespace Probe\Order;

final class ConfigProvider
{
    public function __invoke(): array
    {
        return [
            'shop' => ['prefix' => 'order'],
            'dependencies' => [Shop::class => ShopFactory::class],
        ];
    }
}
