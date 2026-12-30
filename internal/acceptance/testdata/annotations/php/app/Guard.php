<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::read'], priority: 10)]
final class Guard extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point): mixed
    {
        $point->getInstance()->trace[] = 'guard';
        $key = $point->getArguments()[0];
        if ($key === 'stop') {
            return 'denied';
        }
        $point->arguments['keys']['key'] = strtoupper($key);
        $result = $point->process();
        if ($key === 'twice') {
            return $point->process();
        }
        return $result;
    }
}
