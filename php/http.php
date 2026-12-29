<?php
declare(strict_types=1);

use Hyperf\Cache\Driver\RedisDriver;
use Hyperf\Codec\Packer\JsonPacker;
use Hyperf\Context\ApplicationContext;
use Hyperf\Context\Context;
use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Database\Events\TransactionCommitted;
use Hyperf\Database\Exception\UniqueConstraintViolationException;
use Hyperf\Database\Model\Register;
use Hyperf\Di\Container;
use Hyperf\HttpMessage\Server\Response;
use Hyperf\HttpMessage\Stream\SwooleStream;
use Hyperf\HttpServer\Contract\RequestInterface;
use Hyperf\HttpServer\Router\DispatcherFactory;
use Hyperf\HttpServer\Server;
use Swoole\Coroutine\Http\Server as HttpHost;

/** Synthetic delivery fault is confined to a loopback-only fixture. */
final class OrderCommit
{
    public bool $committed = false;
    public array $steps = [];

    public function __construct(public string $id, public string $tenant, private string $fault) {}

    public static function afterCommit(TransactionCommitted $event): void
    {
        $current = Context::get(self::class);
        if (!$current instanceof self || $event->connection->transactionLevel() !== 0) {
            return;
        }
        $current->committed = true;
        $current->steps[] = 'commit';
        if ($current->fault === 'after') {
            throw new PostCommitError('controlled delivery failure');
        }
        $current->deliver();
    }

    public function deliver(): void
    {
        $db = Register::resolveConnection();
        if ($db->transactionLevel() !== 0 || $db->getPdo()->inTransaction()) {
            throw new LogicException('invalidation inside an open transaction');
        }
        $pending = $db->table('m3_outbox')->where('order_id', '=', $this->id)->where('tenant', '=', $this->tenant);
        $row = (clone $pending)->first();
        if ($row === null) {
            throw new LogicException('order without outbox row');
        }
        if ((int) $row->sent === 1) {
            return;
        }
        // The cache driver maps DEL 0 (already absent) and false (I/O error)
        // to the same bool. Inspect the underlying Hyperf Redis result instead.
        $cache = new RedisDriver(ApplicationContext::getContainer(), ['prefix' => '', 'packer' => JsonPacker::class]);
        $removed = $cache->getConnection()->del("m3:order:{$this->tenant}:{$this->id}");
        if ($removed === false) {
            throw new RuntimeException('Redis DEL failed');
        }
        $this->steps[] = 'delete';
        $pending->where('sent', '=', 0)->update(['sent' => 1]);
        $this->steps[] = 'sent';
    }
}

final class HttpOrders
{
    public function __construct(private RequestInterface $request) {}

    public function store(): Response
    {
        $fault = getenv('M3_INJECT') === '1' ? $this->request->header('X-M3-Fault', 'none') : 'none';
        try {
            $record = json_decode((string) $this->request->getBody(), false, 512, JSON_THROW_ON_ERROR);
            if (!is_object($record) || !is_string($record->id ?? null) || !preg_match('/\A(?:0|[1-9]\d{0,19})\z/', $record->id)
                || !is_string($record->tenant ?? null) || !is_string($record->amount ?? null)
                || !isset($record->placed_at, $record->version) || !property_exists($record, 'payload')
                || !in_array($fault, ['before', 'after', 'none'], true)) {
                throw new InvalidArgumentException('invalid fixture input');
            }
        } catch (InvalidArgumentException|JsonException $e) {
            return $this->response(400, 'invalid');
        }
        $delivery = new OrderCommit($record->id, $record->tenant, $fault);
        Context::set(OrderCommit::class, $delivery);
        try {
            $db = Register::resolveConnection();
            try {
                $db->transaction(function () use ($db, $record, $delivery, $fault) {
                    insertOrder($record);
                    $delivery->steps[] = 'insert';
                    $db->table('m3_outbox')->insert(['order_id' => $record->id, 'tenant' => $record->tenant]);
                    $db->table('m4_outbox')->insert(['event_id'=>'order:'.$record->id.':1','order_id'=>$record->id,'tenant'=>$record->tenant,'version'=>$record->version,'amount'=>$record->amount,'note'=>$record->note??null]);
                    $delivery->steps[] = 'outbox';
                    if ($fault === 'before') {
                        throw new AbortProbe('before commit');
                    }
                });
            } catch (AbortProbe $e) {
                $delivery->steps[] = 'rollback';
                return $this->response(409, 'rolled_back', $delivery);
            } catch (UniqueConstraintViolationException $e) {
                if ($delivery->committed) {
                    throw $e;
                }
                $seen = loadOrder($record->id);
                if ($seen === null) {
                    throw $e;
                }
                if (!self::same($seen, $record)) {
                    return $this->response(409, 'conflict', $delivery);
                }
                $delivery->committed = true;
                $delivery->steps[] = 'replay';
                $delivery->deliver();
                return $this->response(200, 'replayed', $delivery);
            }
            if (!$delivery->committed) {
                throw new LogicException('missing level-0 transaction event');
            }
            return $this->response(201, 'committed', $delivery);
        } catch (Throwable $e) {
            if (!$e instanceof PostCommitError) {
                fwrite(STDERR, $e::class . ' ' . $e->getMessage() . PHP_EOL);
            }
            if ($delivery->committed) {
                return $this->response(202, 'pending', $delivery);
            }
            return $this->response(500, 'error', $delivery);
        } finally {
            Context::destroy(OrderCommit::class);
        }
    }

    // Preserve scalar types and distinguish empty lists from empty objects.
    // Sorting applies only to object members, never to list positions.
    private static function typed(mixed $value): array
    {
        if (is_object($value)) {
            $map = (array) $value;
            ksort($map, SORT_STRING);
            return ['object', array_map(self::typed(...), $map)];
        }
        if (is_array($value)) {
            return ['list', array_map(self::typed(...), $value)];
        }
        return ['scalar', $value];
    }

    private static function same(array $seen, object $record): bool
    {
        foreach (['id', 'tenant', 'amount', 'note', 'version', 'placed_at'] as $field) {
            if ($seen[$field] !== ($record->{$field} ?? null)) {
                return false;
            }
        }
        return self::typed($seen['payload']) === self::typed($record->payload);
    }

    private function response(int $status, string $state, ?OrderCommit $order = null): Response
    {
        $body = json_encode(['id' => $order?->id, 'state' => $state, 'steps' => $order?->steps], JSON_THROW_ON_ERROR);
        return (new Response())->withStatus($status)->withHeader('Content-Type', 'application/json')
            ->withBody(new SwooleStream($body));
    }
}

function serve(Container $container, int $port): void
{
    Swoole\Coroutine\run(function () use ($container, $port) {
        $host = new HttpHost('127.0.0.1', $port, false, true);
        $container->get(DispatcherFactory::class)->getRouter('http')->post('/orders', [HttpOrders::class, 'store']);
        $server = $container->get(Server::class);
        $server->initCoreMiddleware('http');
        CoordinatorManager::until(Constants::WORKER_START)->resume();
        $host->handle('/', [$server, 'onRequest']);
        Swoole\Process::signal(SIGTERM, static function () use ($host) {
            Swoole\Process::signal(SIGTERM, null);
            $host->shutdown();
        });
        echo "READY\n";
        $host->start();
    });
}
