<?php
declare(strict_types=1);

use FastRoute\Dispatcher;
use Hyperf\Context\RequestContext;
use Hyperf\HttpMessage\Server\Request as ServerRequest;
use Hyperf\HttpServer\Request;
use Hyperf\HttpServer\Router\Dispatched;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

parse_str('id=2&tag=one&tag=two', $query);
parse_str('id=3&note=hello+world', $post);
$route = new Dispatched([Dispatcher::FOUND, null, ['id' => '1']]);
$request = (new ServerRequest('POST', '/users/1'))
    ->withAttribute(Dispatched::class, $route)
    ->withQueryParams($query)
    ->withParsedBody($post);
RequestContext::set($request);
$input = new Request();
echo json_encode([
    'route' => $input->route('id'),
    'query' => $input->query('id'),
    'post' => $input->post('id'),
    'note' => $input->post('note'),
    'input' => $input->input('id'),
    'tag' => $input->query('tag'),
], JSON_THROW_ON_ERROR), PHP_EOL;
