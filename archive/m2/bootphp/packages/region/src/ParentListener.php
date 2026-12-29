<?php
declare(strict_types=1);

namespace Probe\Region;

use Hyperf\Event\Contract\ListenerInterface;

final class ParentListener implements ListenerInterface
{
    public function listen(): array
    {
        return [OrderEvent::class];
    }

    public function process(object $event): void
    {
        $event->trace[] = 'parent';
    }
}
