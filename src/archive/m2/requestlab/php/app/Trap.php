<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;
use Hyperf\ExceptionHandler\ExceptionHandler;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Swow\Psr7\Message\ResponsePlusInterface;

final class Trap extends ExceptionHandler
{
    public function isValid(\Throwable $throwable): bool { return $throwable instanceof \DomainException; }

    public function handle(\Throwable $throwable, ResponsePlusInterface $response)
    {
        Lifecycle::step('trap');
        if (Context::get('mode') === 'trap') {
            throw new \RuntimeException('second failure');
        }
        $this->stopPropagation();
        return $response->setStatus(409)->setBody(new SwooleStream($throwable->getMessage()));
    }
}
