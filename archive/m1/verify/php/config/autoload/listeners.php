<?php
declare(strict_types=1);
return [
    Hyperf\ExceptionHandler\Listener\ErrorExceptionHandler::class,
    App\Lifecycle::class,
    App\Audit::class => 1,
    App\Check::class => 20,
];
