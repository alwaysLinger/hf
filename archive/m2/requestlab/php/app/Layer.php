<?php
declare(strict_types=1);
namespace App;

use Hyperf\HttpMessage\Server\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Psr\Http\Message\{ResponseInterface, ServerRequestInterface};
use Psr\Http\Server\{MiddlewareInterface, RequestHandlerInterface};

abstract class Layer implements MiddlewareInterface
{
    public function process(ServerRequestInterface $request, RequestHandlerInterface $handler): ResponseInterface
    {
        $mode = $request->getHeaderLine('X-Mode');
        $name = static::NAME;
        Lifecycle::step("$name.in");
        if ($mode === "$name.in") {
            throw new \DomainException($mode);
        }
        if ($mode === 'deny' && $name === 'tenant') {
            Lifecycle::step('deny');
            return (new Response())->withStatus(403)->withBody(new SwooleStream('denied'));
        }
        $response = $handler->handle($request);
        Lifecycle::step("$name.out");
        if ($mode === "$name.out") {
            throw new \DomainException($mode);
        }
        return $response->withAddedHeader('X-Layer', $name);
    }
}
