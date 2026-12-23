<?php

declare(strict_types=1);

namespace WeavingDemo;

use Hyperf\Di\Aop\AbstractAspect;
use Hyperf\Di\Aop\ProceedingJoinPoint;

abstract class TraceAspect extends AbstractAspect
{
    public function process(ProceedingJoinPoint $point): mixed
    {
        $target = $point->getInstance();
        $tag = static::TAG . '.';
        $target->trace[] = $tag . 'before:' . $point->methodName;
        try {
            $value = $point->process();
            $target->trace[] = $tag . 'after:' . $value;
            return $value;
        } catch (\Throwable $error) {
            $target->trace[] = $tag . 'catch:' . $error->getMessage();
            throw $error;
        } finally {
            $target->trace[] = $tag . 'finally';
        }
    }
}
