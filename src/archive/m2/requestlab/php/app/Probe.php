<?php
declare(strict_types=1);
namespace App;

use Hyperf\HttpMessage\Server\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Hyperf\HttpServer\Contract\RequestInterface;
use Hyperf\HttpServer\Router\Dispatched;

final class Probe
{
    public function __construct(private RequestInterface $request) {}

    public function show(): Response
    {
        Lifecycle::step('show');
        $mode = $this->request->header('X-Mode');
        if ($mode === 'controller' || $mode === 'trap') {
            throw new \DomainException($mode);
        }
        $pattern = $this->request->getAttribute(Dispatched::class)->handler->route;
        $text = implode('|', [$pattern, $this->request->route('id', '-'), $this->request->route('name', '-')]);
        return (new Response())->withBody(new SwooleStream($text));
    }

    public function explicit(): Response
    {
        Lifecycle::step('explicit');
        return (new Response())->withStatus(202)->withBody(new SwooleStream('hidden'));
    }

    public function body(): Response
    {
        Lifecycle::step('body');
        $r = $this->request;
        $key = $r->header('X-Key', 'v');
        $data = [$r->has($key), $r->input($key, '-'), $r->query($key, '-'), $r->post($key, '-')];
        return (new Response())->withHeader('Content-Type', 'application/json')
            ->withBody(new SwooleStream(json_encode($data, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR)));
    }
}
