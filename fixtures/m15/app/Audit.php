<?php

declare(strict_types=1);

namespace M15;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::read'], priority: 10)]
class Audit extends AbstractAspect
{
    public function __construct(private Trace $trace) {}

    public function process(ProceedingJoinPoint $point): mixed
    {
        $this->trace->steps[] = 'audit.before';
        try {
            return $point->process();
        } finally {
            $this->trace->steps[] = 'audit.after';
        }
    }
}
