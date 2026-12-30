<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\Context\Context;
use Swoole\Coroutine;

final class Reader
{
    public array $trace = [];

    public function read(string $key): string
    {
        $this->trace[] = $key;
        if ($key === 'FAIL') {
            throw new \RuntimeException('failed');
        }
        if (strtolower($key) === 'cancel') {
            try {
                Coroutine::sleep(2);
                return Coroutine::isCanceled() ? 'canceled' : 'expired';
            } finally {
                $this->trace[] = 'cleanup';
            }
        }
        if (Coroutine::getCid() > 0) {
            Context::set('reader', $key);
            Coroutine::sleep(0.001);
            return Context::get('reader');
        }
        return $key;
    }

    public function through(string $key): string
    {
        return $this->read($key);
    }

    public function status(string $key): string
    {
        return $key;
    }
}
