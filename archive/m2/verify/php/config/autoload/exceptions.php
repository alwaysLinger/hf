<?php
declare(strict_types=1);
return ['handler' => ['http' => [
    App\Conflict::class,
    Hyperf\HttpServer\Exception\Handler\HttpExceptionHandler::class,
]]];
