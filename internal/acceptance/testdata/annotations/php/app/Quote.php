<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\RpcServer\Annotation\RpcService;

#[RpcService(name: 'QuoteService')]
final class Quote
{
    public function price(int $amount): int
    {
        return $amount * 2;
    }
}
