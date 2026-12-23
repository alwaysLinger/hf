<?php
declare(strict_types=1);
namespace App;

use Hyperf\Event\Contract\ListenerInterface;

final class Audit implements ListenerInterface
{
    public function listen(): array { return [Message::class]; }

    public function process(object $event): void
    {
        Trace::add('audit');
        $event->text .= '|audited';
    }
}
