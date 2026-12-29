<?php
declare(strict_types=1);

use FastRoute\DataGenerator;
use FastRoute\Dispatcher;
use FastRoute\RouteParser;
use Hyperf\HttpServer\MiddlewareManager;
use Hyperf\HttpServer\Router\RouteCollector;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$router = new RouteCollector(new RouteParser\Std(), new DataGenerator\GroupCountBased());
$router->addGroup('/api', static function (RouteCollector $api) {
    $api->addGroup('/v1', static function (RouteCollector $v1) {
        $v1->addRoute(['get', 'post'], '/files/{id}', 'show', ['middleware' => ['endpoint']]);
    }, ['middleware' => ['version']]);
}, ['middleware' => ['outer']]);
$dispatch = new Dispatcher\GroupCountBased($router->getData());
$out = [];
foreach (json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR) as [$method, $path]) {
    $result = $dispatch->dispatch($method, $path);
    if ($result[0] === Dispatcher::FOUND) {
        $handler = $result[1];
        $layers = MiddlewareManager::get('http', $handler->route, $method);
        $out[] = [200, $result[2]['id'], implode(',', $layers), ''];
    } elseif ($result[0] === Dispatcher::METHOD_NOT_ALLOWED) {
        $out[] = [405, '', '', implode(', ', $result[1])];
    } else {
        $out[] = [404, '', '', ''];
    }
}
echo json_encode($out, JSON_THROW_ON_ERROR), PHP_EOL;
