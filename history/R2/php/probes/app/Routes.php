<?php
declare(strict_types=1);

namespace Probe;

use Hyperf\HttpServer\Annotation\Controller;
use Hyperf\HttpServer\Annotation\GetMapping;
use Hyperf\HttpServer\Annotation\Middleware;

#[Controller]
final class Routes
{
    #[GetMapping('/sample')]
    #[Middleware('A', 5)]
    #[Middleware('B', 9)]
    #[Middleware('A', 7)]
    public function sample(): void
    {
    }
}
