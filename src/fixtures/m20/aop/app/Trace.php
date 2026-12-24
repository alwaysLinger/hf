<?php

declare(strict_types=1);

namespace M20Aop;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::Read*', Reader::class . '::ReadOne'], priority: 100)]
class Trace extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point): mixed
    {
        $reader = $point->getInstance();
        $reader->steps[] = 'before:' . $point->methodName;
        try {
            return $point->process();
        } finally {
            $reader->steps[] = 'after:' . $point->methodName;
        }
    }
}
