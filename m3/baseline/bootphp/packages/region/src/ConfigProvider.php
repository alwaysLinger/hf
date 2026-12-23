<?php
declare(strict_types=1);

namespace Probe\Region;

final class ConfigProvider
{
    public function __invoke(): array
    {
        return [
            'shop' => ['region' => 'cn'],
            'listeners' => [
                BootListener::class,
                ParentListener::class => 10,
                AuditListener::class => 20,
            ],
        ];
    }
}
