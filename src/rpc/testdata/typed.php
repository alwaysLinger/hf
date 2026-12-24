<?php

declare(strict_types=1);

use Hyperf\JsonRpc\DataFormatter;
use Hyperf\JsonRpc\PathGenerator;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\ErrorResponse;
use Hyperf\Rpc\Request;
use Hyperf\Rpc\Response;
use Swoole\Coroutine\Http\Server;

const ORDER_ID = '18446744073709551615';
const AMOUNT = '1234567890123456.7890';

function check(bool $ok, string $message): void
{
    if (!$ok) {
        throw new RuntimeException($message);
    }
}

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Rpc\\', "$home/hyperf/src/rpc/src/");
$loader->addPsr4('Hyperf\\JsonRpc\\', "$home/hyperf/src/json-rpc/src/");
$context = new Context();
$formatter = new DataFormatter($context);
$method = (new PathGenerator())->generate('App\\PricingService', 'quote');
check($method === '/pricing/quote', 'unexpected RPC path');
$endpoint = $argv[1];
check(preg_match('~^http://127\.0\.0\.1:[0-9]+/rpc$~D', $endpoint) === 1, 'loopback only');

// PHP calls the Go HTTP handler. The RPC ID and the trace request ID are distinct.
$context->setData(['request_id' => 'php-typed', 'traceparent' => '00-1234567890abcdef1234567890abcdef-0123456789abcdef-01']);
$send = static function (array $params, int|string $id) use ($endpoint, $formatter, $method): array {
    $message = $formatter->formatRequest(new Request($method, $params, $id));
    $options = stream_context_create(['http' => [
        'method' => 'POST', 'header' => "Content-Type: application/json\r\nConnection: close",
        'timeout' => 4, 'follow_location' => 0, 'content' => json_encode($message, JSON_THROW_ON_ERROR),
    ]]);
    $reply = json_decode(file_get_contents($endpoint, false, $options), true, flags: JSON_THROW_ON_ERROR);
    check($reply['jsonrpc'] === '2.0' && $reply['id'] === $id, 'RPC ID or version changed');
    check($reply['context']['request_id'] === 'php-typed', 'request ID changed');
    $trace = $reply['context']['traceparent'];
    $parent = $message['context']['traceparent'];
    check(substr($trace, 0, 35) === substr($parent, 0, 35) && $trace !== $parent, 'missing child span');
    return $reply;
};
foreach ([
    $send(['amount' => AMOUNT, 'id' => ORDER_ID], 9007199254740993),
    $send([ORDER_ID, AMOUNT], 'php-call'),
] as $reply) {
    check($reply['result']['id'] === ORDER_ID && $reply['result']['amount'] === AMOUNT, 'lost precision');
}
check($send([42, AMOUNT], 'bad')['error']['code'] === -32602, 'numeric order ID accepted');
$failure = $send(['404', AMOUNT], 'absent')['error'];
check($failure['code'] === 404 && $failure['message'] === 'Order missing' && $failure['data'] === ['reason' => 'absent'], 'business error');
$context->clear();

// A bounded Swoole endpoint exercises the real Hyperf response formatter.
// It does not load the Hyperf HTTP kernel or perform service discovery.
Swoole\Coroutine\run(static function () use ($context, $formatter, $method): void {
    $server = new Server('127.0.0.1', 0);
    $count = 0;
    $server->handle('/rpc', static function ($req, $res) use ($server, &$count, $context, $formatter, $method): void {
        $raw = $req->rawContent();
        check($req->server['request_method'] === 'POST' && strlen($raw) <= 1048576, 'invalid HTTP request');
        $request = json_decode($raw, true, flags: JSON_THROW_ON_ERROR);
        check($request['jsonrpc'] === '2.0' && $request['method'] === $method, 'invalid method');
        $id = $request['id'];
        $meta = $request['context'];
        check($id === 'go-typed' && $meta['request_id'] === $id && $req->header['x-request-id'] === $id, 'missing request ID');
        check($meta['traceparent'] === $req->header['traceparent'] && $meta['deadline_ms'] > 0, 'missing metadata');
        $context->setData($meta);
        $params = $request['params'];
        check(count($params) === 2 && $params['amount'] === AMOUNT, 'named amount');
        check($params['id'] === [ORDER_ID, '404', 'malformed'][$count], 'unexpected order ID');
        $reply = match (++$count) {
            1 => $formatter->formatResponse(new Response($id, $params)),
            2 => $formatter->formatErrorResponse(new ErrorResponse($id, 404, 'Order missing', ['reason' => 'absent'])),
            3 => $formatter->formatResponse(new Response($id, ['id' => ORDER_ID, 'amount' => 123])),
        };
        $context->clear();
        $res->header('Content-Type', 'application/json');
        $res->end(json_encode($reply, JSON_THROW_ON_ERROR));
        if ($count === 3) {
            $server->shutdown();
        }
    });
    echo $server->port, PHP_EOL;
    fflush(STDOUT);
    $server->start();
    check($count === 3, 'incomplete HTTP fixture');
});
