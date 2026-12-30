<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\AsyncQueue\Driver\RedisDriver;
use Hyperf\AsyncQueue\JobInterface;

// Capture the real aspect's job without a broker. No Redis methods are used.
final class RecordingDriver extends RedisDriver
{
    public array $jobs = [];

    public function __construct(array $config)
    {
    }

    public function push(JobInterface $job, int $delay = 0): bool
    {
        $this->jobs[] = [$job, $delay];
        return true;
    }
}
