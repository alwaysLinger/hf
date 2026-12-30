<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\AsyncQueue\Annotation\AsyncQueueMessage;
use Hyperf\Cache\Annotation\Cacheable;
use Hyperf\CircuitBreaker\Annotation\CircuitBreaker;
use Hyperf\CircuitBreaker\Exception\TimeoutException;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Crontab\Annotation\Crontab;
use Hyperf\Di\Annotation\Inject;
use Hyperf\Event\Annotation\Listener;
use Hyperf\Event\Contract\ListenerInterface;
use Hyperf\HttpServer\Annotation\Controller;
use Hyperf\HttpServer\Annotation\GetMapping;
use Hyperf\HttpServer\Annotation\Middleware;
use Hyperf\Retry\Annotation\Retry;
use Hyperf\Retry\Policy\ClassifierRetryPolicy;
use Hyperf\Retry\Policy\MaxAttemptsRetryPolicy;
use Hyperf\Validation\Annotation\Scene;

#[Controller(prefix: '/demo')]
#[Middleware('audit', priority: 2)]
#[Listener]
final class Orders implements ListenerInterface
{
    #[Inject]
    public ConfigInterface $config;
    public int $events = 0;
    public int $reads = 0;
    public int $attempts = 0;
    public int $failures = 0;
    public array $sent = [];

    #[GetMapping(path: '{id}')]
    #[Middleware('auth', priority: 10)]
    #[Scene('edit', argument: 'form')]
    public function show(string $id): string
    {
        return 'order:' . $id;
    }

    public function listen(): array
    {
        return [\stdClass::class];
    }

    public function process(object $event): void
    {
        ++$this->events;
    }

    #[Crontab(rule: '* * * * *', name: 'inspect')]
    public function tick(): string
    {
        return 'done';
    }

    #[Cacheable(prefix: 'orders', ttl: 60)]
    public function cached(int $id): string
    {
        return $id . ':' . ++$this->reads;
    }

    #[AsyncQueueMessage(pool: 'demo', delay: 3, maxAttempts: 2)]
    public function send(int $id): void
    {
        $this->sent[] = $id;
    }

    #[Retry(policies: [ClassifierRetryPolicy::class, MaxAttemptsRetryPolicy::class], maxAttempts: 2)]
    public function retried(): string
    {
        if (++$this->attempts === 1) {
            throw new \RuntimeException('transient');
        }
        return 'ready';
    }

    #[CircuitBreaker(failCounter: 1, fallback: 'fallback')]
    public function fragile(): string
    {
        ++$this->failures;
        throw new TimeoutException('injected timeout', 'slow');
    }

    public function fallback(): string
    {
        return 'fallback';
    }
}
