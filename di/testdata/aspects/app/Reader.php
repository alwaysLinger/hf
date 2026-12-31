<?php

declare(strict_types=1);

namespace M19;

class Reader
{
    public function __construct(private Trace $trace) {}

    public function readOne(string $key): string
    {
        $this->trace->steps[] = 'body';
        return 'one:' . $key;
    }

    public function readAll(string $key): string
    {
        $this->trace->steps[] = 'body';
        return 'all:' . $key;
    }

    public function write(string $key): string
    {
        $this->trace->steps[] = 'body';
        return 'write:' . $key;
    }
}
