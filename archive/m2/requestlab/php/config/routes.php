<?php
declare(strict_types=1);
use Hyperf\HttpServer\Router\Router;
use App\{Probe, Tenant, Endpoint, Version};

Router::get('/outside', [Probe::class, 'show']);
Router::addGroup('/api', static function () {
    Router::get('/version', [Probe::class, 'show']);
    Router::addGroup('/v1', static function () {
        $show = [Probe::class, 'show'];
        $edge = ['middleware' => [Endpoint::class]];
        Router::get('/users/new', $show, $edge);
        Router::head('/users/new', [Probe::class, 'explicit'], $edge);
        Router::get('/users/{id}', $show, $edge);
        Router::post('/users/{id}', $show, $edge);
        Router::get('/a/{id}/last', $show, $edge);
        Router::get('/a/first/{name}', $show, $edge);
        Router::get('/b/first/{name}', $show, $edge);
        Router::get('/b/{id}/last', $show, $edge);
        Router::post('/body', [Probe::class, 'body'], $edge);
    }, ['middleware' => [Version::class]]);
}, ['middleware' => [Tenant::class]]);
