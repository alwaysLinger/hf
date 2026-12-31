<?php

declare(strict_types=1);

namespace M20Aop;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::ReadOne'], priority: 10)]
class Guard extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point): mixed
    {
        $point->getInstance()->steps[] = 'guard';
        [$key] = $point->getArguments();
        return $key === 'private' ? 'denied' : $point->process();
    }
}
