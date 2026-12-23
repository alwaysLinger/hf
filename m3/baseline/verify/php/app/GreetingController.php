<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;
use Hyperf\Contract\ContainerInterface;
use Hyperf\HttpMessage\Server\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Psr\EventDispatcher\EventDispatcherInterface;

final class GreetingController
{
    public function __construct(private Greeting $greeting, private EventDispatcherInterface $events, private ContainerInterface $container) {}

    public function show(string $name): Response
    {
        Trace::add('controller');
        Trace::add($this->container->get(Greeting::class) === $this->greeting ? 'shared' : 'different');
        Trace::add($this->container->make(Greeting::class) !== $this->greeting ? 'fresh' : 'reused');
        if (Context::get('mode') === 'yield') {
            Context::set('begin', hrtime(true));
            \Swoole\Coroutine::sleep(0.015);
            Context::set('end', hrtime(true));
        }
        $e = new Message($this->greeting->render($name));
        $this->events->dispatch($e);
        return (new Response())->withHeader('X-Id', Context::get('id'))->withBody(new SwooleStream($e->text));
    }
}
