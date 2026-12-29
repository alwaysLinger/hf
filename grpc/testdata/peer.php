<?php
declare(strict_types=1);

use Google\Protobuf\StringValue;
use Hyperf\Context\ApplicationContext;
use Hyperf\Coroutine\Channel\Pool;
use Hyperf\Grpc\{Parser,PathGenerator,StatusCode};
use Hyperf\GrpcClient\BaseClient;
use Hyperf\GrpcServer\{CoreMiddleware,ResponseEmitter};
use Hyperf\HttpMessage\Server\Response;
use Hyperf\ResourceGrpc\GrpcResource;
use Psr\Container\ContainerInterface;
use Swow\Psr7\Message\ResponsePlusInterface;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Grpc', 'GrpcClient', 'GrpcServer', 'Resource', 'ResourceGrpc', 'Rpc'] as $component) {
    $name = strtolower(preg_replace('/(?<!^)[A-Z]/', '-$0', $component));
    $loader->addPsr4("Hyperf\\$component\\", "$home/hyperf/src/$name/src/");
}
foreach (['Google', 'GPBMetadata'] as $ns) {
    $loader->addPsr4($ns . '\\', getenv('M5_PROTOBUF_ROOT') . "/src/$ns/");
}

final class OrderResource extends GrpcResource
{
    public function expect(): string { return StringValue::class; }
}

function order(string $id): StringValue
{
    return (new OrderResource(['value' => $id, 'ignored' => null]))->toMessage();
}

final class OrdersClient extends BaseClient
{
    public function find(string $path, string $id): array
    {
        [$reply, $status] = $this->_simpleRequest(
            $path,
            order($id),
            [StringValue::class, 'mergeFromString'],
            ['x-request-id' => 'php-grpc-42', 'grpc-timeout' => $id === 'expire' ? '150m' : '2S']
        )->wait();
        if ($id === 'expire') {
            $raw = $status->rawResponse;
            return [$status->code, $raw?->statusCode, $raw?->errCode, $raw?->headers['grpc-status'] ?? null];
        }
        return [
            $reply?->getValue(), (int) $status->code,
            $status->metadata['x-request-id'][0] ?? null, $status->rawResponse?->streamId,
        ];
    }
}

// Only expose the real gRPC response construction, without requiring a whole HTTP router.
final class Responder extends CoreMiddleware
{
    public function __construct() {}
    protected function response(): ResponsePlusInterface { return new Response(); }
    public function make(string $id): ResponsePlusInterface
    {
        if ($id === 'missing') {
            return $this->handleResponse(null, 200, StatusCode::NOT_FOUND, 'missing');
        }
        return $this->handleResponse(order($id));
    }
}

function output(mixed $v): void
{
    fwrite(STDOUT, json_encode($v, JSON_THROW_ON_ERROR) . PHP_EOL);
    fflush(STDOUT);
}

$method = (new PathGenerator())->generate('Shop\OrderService', 'Find');
$key = '9007199254740993';
switch ($argv[1]) {
    case 'frame':
        $frame = Parser::serializeMessage(order($key));
        $bad = substr_replace($frame, "\x00\x00\x00\x01", 1, 4);
        output([$method, bin2hex($frame), Parser::unpack($frame) === Parser::unpack($bad),
            PHP_VERSION, swoole_version()]);
        break;
    case 'call':
        ApplicationContext::setContainer(new class implements ContainerInterface {
            public function has(string $id): bool { return $id === Pool::class; }
            public function get(string $id): mixed
            {
                if ($this->has($id)) { return Pool::getInstance(); }
                throw new RuntimeException('unexpected dependency: ' . $id);
            }
        });
        Swoole\Coroutine\run(function () use ($argv, $method, $key) {
            $client = new OrdersClient('http://' . $argv[2], ['timeout' => 3.0, 'retry_attempts' => 1]);
            try {
                output([
                    $client->find($method, $key),
                    $client->find($method, 'missing'),
                    $client->find($method, 'wait'),
                    $client->find($method, 'expire'),
                ]);
            } finally {
                $client->close();
            }
        });
        break;
    case 'serve':
        Swoole\Coroutine\run(function () use ($method) {
            $server = new Swoole\Coroutine\Http\Server('127.0.0.1', 0, false, true);
            $server->set(['open_http2_protocol' => true]);
            $server->handle($method, function ($req, $out) {
                $id = Parser::deserializeMessage([StringValue::class, 'mergeFromString'], $req->rawContent())->getValue();
                if ($id === 'wait') { Swoole\Coroutine::sleep(0.6); }
                $response = (new Responder())->make($id);
                $response->addHeader('x-has-budget', isset($req->header['grpc-timeout']) ? 'yes' : 'no');
                $response->addHeader('x-request-id', $req->header['x-request-id'] ?? '');
                (new ResponseEmitter(null))->emit($response, $out);
            });
            output($server->port);
            $server->start();
        });
        break;
    default:
        throw new RuntimeException('unknown fixture mode');
}
