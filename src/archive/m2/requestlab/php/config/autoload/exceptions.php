<?php
declare(strict_types=1);
return ['handler' => ['http' => [
    App\Trap::class,
    Hyperf\HttpServer\Exception\Handler\HttpExceptionHandler::class,
]]];
