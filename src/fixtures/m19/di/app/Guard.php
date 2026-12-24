<?php

declare(strict_types=1);

namespace M19;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::readOne'], priority: 10)]
class Guard extends AbstractAspect
{
    public function __construct(private Trace $trace) {}

    public function process(ProceedingJoinPoint $point): mixed
    {
        [$key] = $point->getArguments();
        $this->trace->steps[] = 'guard:' . $key;
        return $key === 'tenant/private' ? 'denied' : $point->process();
    }
}
