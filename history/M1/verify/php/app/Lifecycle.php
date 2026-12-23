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

    public function process(object $event): void
    {
        if ($event instanceof RequestReceived) {
            Trace::add(Context::has('id') ? 'leak' : 'received');
            Context::set('id', $event->request->getHeaderLine('X-Id'));
            return;
        }
        $status = $event->response?->getStatusCode();
        $state = $event->getThrowable() ? 'error' : 'ok';
        if ($event instanceof RequestHandled) {
            Trace::add("handled/$status/$state");
            return;
        }
        Trace::add("terminated/$status/$state");
        $data = ['id' => Context::get('id'), 'steps' => Context::get('steps'), 'begin' => Context::get('begin', 0), 'end' => Context::get('end', 0)];
        file_put_contents(getenv('TRACE_FILE'), json_encode($data, JSON_THROW_ON_ERROR) . PHP_EOL, FILE_APPEND | LOCK_EX);
    }
}
