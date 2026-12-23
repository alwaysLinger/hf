<?php
declare(strict_types=1);

namespace Probe;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Rules::class . '::around'], priority: 30)]
final class Outer extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point)
    {
        $target = $point->getInstance();
        $target->events[] = 'outer+';
        try {
            return $point->process();
        } finally {
            $target->events[] = 'outer-';
        }
    }
}
