<?php
declare(strict_types=1);

namespace Probe;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Rules::class . '::around'], priority: 10)]
final class Inner extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point)
    {
        $target = $point->getInstance();
        $target->events[] = 'inner+';
        try {
            return $point->process();
        } finally {
            $target->events[] = 'inner-';
        }
    }
}
