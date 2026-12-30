<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\RateLimit\Annotation\RateLimit;

#[RateLimit(key: 'quote', capacity: 3, consume: 1)]
final class Quota
{
    public int $calls = 0;

    #[RateLimit(consume: 2)]
    public function quote(): int
    {
        return ++$this->calls;
    }
}
