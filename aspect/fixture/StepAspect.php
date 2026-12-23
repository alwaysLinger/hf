<?php

declare(strict_types=1);

namespace LocalAspectProbe;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Target::class . '::step'])]
class StepAspect extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point): mixed
    {
        $target = $point->getInstance();
        $target->trace[] = 'before:' . $point->methodName;
        try {
            $value = $point->process();
            $target->trace[] = 'after:' . $value;
            return $value;
        } catch (\Throwable $e) {
            $target->trace[] = 'catch:' . $e->getMessage();
            throw $e;
        } finally {
            $target->trace[] = 'finally';
        }
    }
}
