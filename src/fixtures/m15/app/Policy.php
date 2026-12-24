<?php

declare(strict_types=1);

namespace M15;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::read'], priority: 100)]
class Policy extends AbstractAspect
{
    public function __construct(private Trace $trace) {}

    public function process(ProceedingJoinPoint $point): mixed
    {
        $this->trace->steps[] = 'policy.before';
        try {
            if ($point->getArguments()[0] === 'private') {
                return 'denied';
            }
            $value = $point->process();
            if ($point->getArguments()[0] === 'repeat') {
                return $point->process();
            }
            return $value;
        } finally {
            $this->trace->steps[] = 'policy.after';
        }
    }
}
