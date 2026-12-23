<?php
declare(strict_types=1);
namespace App;

use Psr\EventDispatcher\StoppableEventInterface;

final class Message implements StoppableEventInterface
{
    public bool $stopped = false;

    public function __construct(public string $text) {}

    public function isPropagationStopped(): bool
    {
        return $this->stopped;
    }
}
