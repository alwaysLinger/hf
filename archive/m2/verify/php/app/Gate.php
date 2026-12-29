<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;
use Hyperf\HttpMessage\Server\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Psr\Http\Message\{ResponseInterface, ServerRequestInterface};
use Psr\Http\Server\{MiddlewareInterface, RequestHandlerInterface};

final class Gate implements MiddlewareInterface
{
    public function process(ServerRequestInterface $request, RequestHandlerInterface $handler): ResponseInterface
    {
        Trace::add('gate.in');
        $mode = $request->getHeaderLine('X-Mode');
        if ($mode === 'deny') {
            Trace::add('deny');
            return (new Response())->withStatus(403)->withBody(new SwooleStream('forbidden'));
        }
        Context::set('mode', $mode);
        $response = $handler->handle($request);
        Trace::add('gate.out');
        return $response;
    }
}
