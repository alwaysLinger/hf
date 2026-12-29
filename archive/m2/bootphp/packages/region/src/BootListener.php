<?php
declare(strict_types=1);

namespace Probe\Region;

use Hyperf\Contract\ConfigInterface;
use Hyperf\Event\Contract\ListenerInterface;
use Hyperf\Framework\Event\BootApplication;

final class BootListener implements ListenerInterface
{
    public array $seen = [];

    public function __construct(private ConfigInterface $config) {}

    public function listen(): array
    {
        return [BootApplication::class];
    }

    public function process(object $event): void
    {
        $this->seen[] = $this->config->get('shop');
    }
}
