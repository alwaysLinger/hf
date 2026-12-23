<?php
declare(strict_types=1);
use Hyperf\HttpServer\Router\Router;
Router::get('/hello/{name}', [App\GreetingController::class, 'show'], ['middleware' => [App\Gate::class]]);
