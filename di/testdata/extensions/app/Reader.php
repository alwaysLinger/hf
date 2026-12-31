<?php

declare(strict_types=1);

namespace M15;

class Reader
{
    public function __construct(public Store $store, private Trace $trace) {}

    public function read(string $key, ?\RuntimeException $failure = null): string
    {
        $this->trace->steps[] = 'body';
        if ($failure) {
            throw $failure;
        }
        return $this->store->read($key);
    }
}
