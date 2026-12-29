<?php

declare(strict_types=1);

namespace M19;

use Hyperf\Di\Annotation\Aspect;
use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

#[Aspect(classes: [Reader::class . '::read*', Reader::class . '::readOne'], priority: 100)]
class Prefix extends AbstractAspect
{
    public function __construct(private Trace $trace) {}

    public function process(ProceedingJoinPoint $point): mixed
    {
        $this->trace->steps[] = 'prefix.before';
        $point->arguments['keys']['key'] = 'tenant/' . $point->arguments['keys']['key'];
        try {
            return $point->process();
        } finally {
            $this->trace->steps[] = 'prefix.after';
        }
    }
}
