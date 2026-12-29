<?php
declare(strict_types=1);

namespace Probe\Order;

final readonly class Shop
{
    public function __construct(public array $settings) {}
}
