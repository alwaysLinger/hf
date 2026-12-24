<?php

declare(strict_types=1);

namespace M15;

use Hyperf\Di\Definition\PriorityDefinition;

final class SecondProvider
{
    public static int $calls = 0;

    public function __invoke(): array
    {
        ++self::$calls;
        return [
            'm15' => ['steps' => ['second'], 'mode' => 'backup'],
            'dependencies' => [
                Store::class => new PriorityDefinition(Backup::class, 10),
                'm15.tie' => new PriorityDefinition(Backup::class, 10),
            ],
        ];
    }
}
