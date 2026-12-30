<?php

declare(strict_types=1);

namespace Probe;

use bandwidthThrottle\tokenBucket\TokenBucket;
use Hyperf\RateLimit\Handler\RateLimitHandler;

// Fixed supply, no time-based refill, no broker. Only Hyperf's policy and
// the generated aspect chain are under test.
final class BucketHandler extends RateLimitHandler
{
    private array $buckets = [];

    public function build(string $key, int $limit, int $capacity, int $timeout): TokenBucket
    {
        return $this->buckets[$key] ??= new Counter($capacity);
    }
}
