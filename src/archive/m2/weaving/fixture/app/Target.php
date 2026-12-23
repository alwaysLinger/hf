<?php

declare(strict_types=1);

namespace WeavingDemo;

class Target
{
    public array $trace = [];

    public function Outer(?\RuntimeException $failure): string
    {
        $this->trace[] = 'outer';
        return $this->Step($failure);
    }

    public function Step(?\RuntimeException $failure): string
    {
        $this->trace[] = 'body';
        if ($failure !== null) {
            throw $failure;
        }
        return 'ok';
    }
}
