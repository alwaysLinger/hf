<?php

declare(strict_types=1);

namespace M20Aop;

final class Reader
{
    public array $steps = [];

    public function ReadOne(string $key): string
    {
        $this->steps[] = 'read';
        if ($key === 'fail') {
            throw new \RuntimeException('failed');
        }
        return 'item:' . $key;
    }

    public function ReadThrough(string $key): string
    {
        $this->steps[] = 'through';
        return $this->ReadOne($key);
    }

    public function Status(string $key): string
    {
        $this->steps[] = 'status';
        return $key;
    }
}
