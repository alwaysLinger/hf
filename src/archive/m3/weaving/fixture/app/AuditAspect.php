<?php

declare(strict_types=1);

namespace WeavingDemo;

use Hyperf\Di\Annotation\Aspect;

#[Aspect(classes: [Target::class . '::Step'], priority: 10)]
class AuditAspect extends TraceAspect
{
    protected const TAG = 'audit';
}
