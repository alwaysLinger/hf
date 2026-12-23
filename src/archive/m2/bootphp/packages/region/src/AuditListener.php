<?php
declare(strict_types=1);

namespace Probe\Region;

use Hyperf\Event\Contract\ListenerInterface;

final class AuditListener implements ListenerInterface
{
    public function listen(): array
    {
        return [Auditable::class];
    }

    public function process(object $event): void
    {
        $event->trace[] = 'interface';
    }
}
