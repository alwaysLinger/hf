<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::read*', Reader::class . '::read'], priority: 100)]
final class Audit extends AbstractAspect
{
    public ?int $priority = 100;

    public function process(ProceedingJoinPoint $point): mixed
    {
        $reader = $point->getInstance();
        $reader->trace[] = 'before';
        try {
            return '[' . $point->process() . ']';
        } finally {
            $reader->trace[] = 'finally';
        }
    }
}
