<?php

declare(strict_types=1);

namespace M15;

use Hyperf\Di\Definition\PriorityDefinition;

final class FirstProvider
{
    public static int $calls = 0;

    public function __invoke(): array
    {
        ++self::$calls;
        return [
            'm15' => ['steps' => ['first'], 'mode' => 'primary'],
            'annotations' => ['scan' => ['paths' => [BASE_PATH . '/app']]],
            'dependencies' => [
                Store::class => new PriorityDefinition(Primary::class, 20),
                'm15.tie' => new PriorityDefinition(Primary::class, 10),
            ],
        ];
    }
}
