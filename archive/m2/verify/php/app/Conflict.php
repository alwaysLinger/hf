<?php
declare(strict_types=1);
namespace App;

use Hyperf\ExceptionHandler\ExceptionHandler;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Swow\Psr7\Message\ResponsePlusInterface;

final class Conflict extends ExceptionHandler
{
    public function isValid(\Throwable $throwable): bool { return $throwable instanceof \DomainException; }

    public function handle(\Throwable $throwable, ResponsePlusInterface $response)
    {
        Trace::add('conflict');
        $this->stopPropagation();
        return $response->setStatus(409)->setBody(new SwooleStream($throwable->getMessage()));
    }
}
