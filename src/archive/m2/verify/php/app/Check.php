<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;
use Hyperf\Event\Contract\ListenerInterface;

final class Check implements ListenerInterface
{
    public function listen(): array { return [Message::class]; }

    public function process(object $event): void
    {
        Trace::add('check');
        if (Context::get('mode') === 'fail') {
            throw new \DomainException('rejected');
        }
        $event->stopped = Context::get('mode') === 'stop';
        $event->text .= '|checked';
    }
}
