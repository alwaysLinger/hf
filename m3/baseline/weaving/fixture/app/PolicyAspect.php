<?php

declare(strict_types=1);

namespace WeavingDemo;

use Hyperf\Di\Annotation\Aspect;

#[Aspect(classes: [Target::class . '::Step'], priority: 100)]
class PolicyAspect extends TraceAspect
{
    protected const TAG = 'policy';
}
