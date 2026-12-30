<?php

declare(strict_types=1);

namespace Probe;

final class Counter
{
    public function __construct(private int $remaining)
    {
    }

    public function consume(int $tokens, &$seconds): bool
    {
        if ($tokens > $this->remaining) {
            $seconds = 60;
            return false;
        }
        $this->remaining -= $tokens;
        return true;
    }
}
