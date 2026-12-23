<?php

declare(strict_types=1);

namespace ExternalTask;

use WeavingDemo\Target;

class Caller
{
    public function __construct(private Target $subject)
    {
    }

    public function invoke(?\RuntimeException $failure): string
    {
        $this->subject->trace[] = 'external';
        return $this->subject->Step($failure);
    }
}
