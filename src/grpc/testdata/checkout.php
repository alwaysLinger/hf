<?php
declare(strict_types=1);

use Google\Protobuf\{StringValue, Struct};
use Hyperf\Context\ApplicationContext;
use Hyperf\Coroutine\Channel\Pool;
use Hyperf\Grpc\PathGenerator;
use Hyperf\GrpcClient\BaseClient;
use Psr\Container\ContainerInterface;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Grpc' => 'grpc', 'GrpcClient' => 'grpc-client', 'Rpc' => 'rpc'] as $ns => $package) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/$package/src/");
}
foreach (['Google', 'GPBMetadata'] as $ns) {
    $loader->addPsr4($ns . '\\', getenv('M5_PROTOBUF_ROOT') . "/src/$ns/");
}

ApplicationContext::setContainer(new class implements ContainerInterface {
    public function has(string $id): bool { return $id === Pool::class; }
    public function get(string $id): mixed
    {
        if ($this->has($id)) { return Pool::getInstance(); }
        throw new RuntimeException('unexpected dependency: ' . $id);
    }
});

final class CheckoutClient extends BaseClient
{
    private const HEADER = ['x-request-id' => 'php-orders', 'grpc-timeout' => '5S'];
    private const DECODE = [Struct::class, 'mergeFromString'];

    public function find(string $id): array
    {
        [$row, $status] = $this->_simpleRequest(
            (new PathGenerator())->generate('Shop\CheckoutService', 'Find'),
            (new StringValue())->setValue($id), self::DECODE, self::HEADER
        )->wait();
        return [(int) $status->code, $status->metadata['x-request-id'][0] ?? null,
            $row?->getFields()['id']->getStringValue(), $row?->getFields()['amount']->getStringValue()];
    }

    public function exchange(array $ids): array
    {
        $stream = $this->_bidiRequest(
            (new PathGenerator())->generate('Shop\CheckoutService', 'Exchange'),
            self::DECODE, self::HEADER
        );
        $replies = [];
        foreach ($ids as $id) {
            $stream->push((new StringValue())->setValue($id));
            [$row, $code] = $stream->recv(3.0);
            if ($code !== 0 || ! $row instanceof Struct) {
                throw new RuntimeException('unexpected stream response ' . $code);
            }
            $replies[] = $row->getFields()['id']->getStringValue();
        }
        $stream->end();
        [$last, , $response] = $stream->recv(3.0);
        if ($last !== null || $response->pipeline || ($response->headers['grpc-status'] ?? null) !== '0') {
            throw new RuntimeException('missing successful grpc-status');
        }
        return $replies;
    }
}

Swoole\Coroutine\run(function () use ($argv) {
    $client = new CheckoutClient('http://' . $argv[1], ['timeout' => 3.0, 'retry_attempts' => 1]);
    try {
        echo json_encode([
            $client->find($argv[2]), $client->find('01'), $client->find('9007199254741315'),
            $client->exchange([$argv[2], $argv[3], $argv[2]]),
        ], JSON_THROW_ON_ERROR), PHP_EOL;
    } finally {
        $client->close();
    }
});
