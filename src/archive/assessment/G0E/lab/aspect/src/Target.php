<?php

declare(strict_types=1);

namespace LocalAspectProbe;

class Target
{
    public array $trace = [];

    public function outer(?\RuntimeException $error): string
    {
        $this->trace[] = 'outer';
        return $this->step($error);
    }

    public function step(?\RuntimeException $error): string
    {
        $this->trace[] = 'body';
        if ($error !== null) {
            throw $error;
        }
        return 'ok';
    }
}
