<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;
use Hyperf\Event\Contract\ListenerInterface;
use Hyperf\HttpServer\Event\{RequestReceived, RequestHandled, RequestTerminated};

final class Lifecycle implements ListenerInterface
{
    public function listen(): array
    {
        return [RequestReceived::class, RequestHandled::class, RequestTerminated::class];
    }

    public static function step(string $value): void
    {
        $line = json_encode([Context::get('id'), $value], JSON_THROW_ON_ERROR);
        file_put_contents(getenv('TRACE_FILE'), $line . PHP_EOL, FILE_APPEND | LOCK_EX);
    }

    public function process(object $event): void
    {
        $mode = $event->request->getHeaderLine('X-Mode');
        if ($event instanceof RequestReceived) {
            Context::set('id', $event->request->getHeaderLine('X-Id'));
            Context::set('mode', $mode);
            $phase = 'received';
            self::step($phase);
        } else {
            $phase = $event instanceof RequestHandled ? 'handled' : 'terminated';
            $status = $event->response?->getStatusCode();
            $state = $event->getThrowable() ? 'error' : 'ok';
            self::step("$phase/$status/$state");
        }
        if ($phase === $mode) {
            self::step('fail.' . $mode);
            throw new \DomainException($mode);
        }
    }
}
