<?php
declare(strict_types=1);
namespace App;

use Psr\Http\Message\{ResponseInterface, ServerRequestInterface};
use Psr\Http\Server\{MiddlewareInterface, RequestHandlerInterface};

final class Outer implements MiddlewareInterface
{
    public function process(ServerRequestInterface $request, RequestHandlerInterface $handler): ResponseInterface
    {
        Trace::add('outer.in');
        $response = $handler->handle($request);
        Trace::add('outer.out');
        return $response->withHeader('X-Outer', '1');
    }
}
