<?php
declare(strict_types=1);

use FastRoute\BadRouteException;
use FastRoute\DataGenerator\GroupCountBased;
use FastRoute\RouteParser\Std;
use Hyperf\HttpServer\Router\RouteCollector;

require $argv[1];
$out = [];
foreach (json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR) as $id => $routes) {
    $router = new RouteCollector(new Std(), new GroupCountBased());
    try {
        $router->addGroup('/root', static function (RouteCollector $r) use ($routes) {
            foreach ($routes as [$method, $path]) {
                $r->addRoute($method, $path, static fn () => '');
            }
        });
        $router->getData();
        $out[$id] = ['ok' => true];
    } catch (BadRouteException $error) {
        $out[$id] = ['ok' => false, 'error' => $error->getMessage()];
    }
}
echo json_encode($out, JSON_THROW_ON_ERROR);
