<?php
declare(strict_types=1);

use Hyperf\Cache\Driver\RedisDriver;
use Hyperf\Codec\Packer\JsonPacker;
use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Database\ConnectionResolverInterface;
use Hyperf\Database\Events\ConnectionEvent;
use Hyperf\Database\Events\QueryExecuted;
use Hyperf\Database\Events\TransactionBeginning;
use Hyperf\Database\Events\TransactionCommitted;
use Hyperf\Database\Events\TransactionRolledBack;
use Hyperf\Database\Model\Events\Event as ModelEvent;
use Hyperf\Database\Model\Model;
use Hyperf\Database\Model\Register;
use Hyperf\Database\Model\Relations\HasMany;
use Hyperf\DbConnection\ConnectionResolver;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Psr\EventDispatcher\EventDispatcherInterface;
use Psr\Log\NullLogger;

define('BASE_PATH', __DIR__);
$loader = require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';
// M2 locks the database, model, pool, DI and cache packages. Add Redis
// from the exact same Hyperf source archive without editing that runtime.
$loader->addPsr4('Hyperf\\Redis\\', getenv('HYPERF_PHP_HOME') . '/hyperf/src/redis/src/');

final class OrderRow extends Model
{
    public bool $timestamps = false;
    public bool $incrementing = false;
    protected string $keyType = 'string';
    protected ?string $table = 'm3_orders';
    protected array $fillable = ['id', 'tenant', 'note', 'amount', 'placed_at', 'payload', 'version'];

    public function lines(): HasMany
    {
        return $this->hasMany(OrderLine::class, 'order_id', 'id')->orderBy('id');
    }
}

final class OrderLine extends Model
{
    public bool $timestamps = false;
    protected ?string $table = 'm3_lines';
}

final class AbortProbe extends RuntimeException {}
final class PostCommitError extends RuntimeException {}

final class Observation
{
    public array $trace = [];
    public array $events = [];
    public array $queries = [];

    public function __construct(private readonly bool $failOnCommit) {}

    public function connection(ConnectionEvent $e): void
    {
        $level = $e->connection->transactionLevel();
        $this->events[] = (new ReflectionClass($e))->getShortName() . '@' . $level;
        $this->trace[] = match ($e::class) {
            TransactionBeginning::class => $level === 1 ? 'begin' : 'begin_inner',
            TransactionCommitted::class => $level === 0 ? 'commit' : 'commit_inner',
            TransactionRolledBack::class => $level === 0 ? 'rollback' : 'rollback_inner',
        };
        // An inner successful transaction also fires TransactionCommitted.
        // Only the level-0 event follows a physical commit.
        if ($this->failOnCommit && $e instanceof TransactionCommitted && $level === 0) {
            throw new PostCommitError('controlled fault after physical commit');
        }
    }

    public function model(ModelEvent $e): void
    {
        $level = $e->getModel()->getConnection()->transactionLevel();
        $this->events[] = (new ReflectionClass($e))->getShortName() . '@' . $level;
        if ($e->getMethod() === 'created') {
            $this->trace[] = 'insert';
        } elseif ($e->getMethod() === 'updated') {
            $this->trace[] = 'update';
        }
    }

    public function query(QueryExecuted $e): void
    {
        $this->queries[] = ['sql' => $e->sql, 'bindings' => $e->bindings];
    }
}

function boot(?Observation $obs): Container
{
    $pool = ['min_connections' => 1, 'max_connections' => 1, 'wait_timeout' => 2.0];
    $name = getenv('M3_DB_NAME') ?: 'm3test';
    if (!preg_match('/\A[a-zA-Z0-9_]+\z/', $name)) {
        throw new InvalidArgumentException('Invalid database name');
    }
    $settings = new Config([
        'databases' => ['default' => [
            'driver' => 'mysql', 'host' => '127.0.0.1', 'port' => (int) (getenv('M3_DB_PORT') ?: 13306),
            'username' => getenv('M3_DB_USER') ?: 'm3', 'password' => getenv('M3_DB_PASS') ?: 'm3test',
            'database' => $name, 'charset' => 'utf8mb4', 'timezone' => '+00:00',
            'options' => [PDO::ATTR_EMULATE_PREPARES => false, PDO::ATTR_TIMEOUT => 3], 'pool' => $pool,
        ]],
        'redis' => ['default' => [
            'host' => '127.0.0.1', 'port' => (int) (getenv('M3_REDIS_PORT') ?: 16379),
            'db' => 0, 'timeout' => 2.0, 'read_timeout' => 2.0, 'pool' => $pool,
        ]],
    ]);
    $listeners = new ListenerProvider();
    if ($obs !== null) {
        $listeners->on(ConnectionEvent::class, [$obs, 'connection']);
        $listeners->on(ModelEvent::class, [$obs, 'model']);
        $listeners->on(QueryExecuted::class, [$obs, 'query']);
    } else {
        $listeners->on(TransactionCommitted::class, [OrderCommit::class, 'afterCommit']);
    }
    if (function_exists('addTrackers')) { addTrackers($listeners); }
    $dispatcher = new EventDispatcher($listeners);
    $container = ApplicationContext::setContainer(new Container(new DefinitionSource([
        ConnectionResolverInterface::class => ConnectionResolver::class,
        Hyperf\Contract\NormalizerInterface::class => Hyperf\Serializer\SimpleNormalizer::class,
        Hyperf\Di\MethodDefinitionCollectorInterface::class => Hyperf\Di\MethodDefinitionCollector::class,
        Hyperf\Contract\ResponseEmitterInterface::class => Hyperf\HttpServer\ResponseEmitter::class,
        Hyperf\HttpServer\Contract\RequestInterface::class => Hyperf\HttpServer\Request::class,
    ])));
    $container->set(ConfigInterface::class, $settings);
    $container->set(StdoutLoggerInterface::class, new class extends NullLogger implements StdoutLoggerInterface {});
    $container->set(EventDispatcherInterface::class, $dispatcher);
    Register::setConnectionResolver($container->get(ConnectionResolverInterface::class));
    Register::setEventDispatcher($dispatcher);
    return $container;
}

function insertOrder(object $record): OrderRow
{
    $attrs = (array) $record;
    $attrs['payload'] = json_encode($record->payload, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE);
    $row = new OrderRow($attrs);
    if (!$row->save()) {
        throw new RuntimeException('insert rejected');
    }
    return $row;
}

function loadOrder(string $id): ?array
{
    $row = OrderRow::query()->where('id', '=', $id)->first();
    if ($row === null) {
        return null;
    }
    return [
        'id' => (string) $row->id, 'tenant' => $row->tenant, 'note' => $row->note,
        'amount' => (string) $row->amount, 'placed_at' => $row->placed_at,
        'payload' => json_decode($row->payload, false, 512, JSON_THROW_ON_ERROR),
        'version' => (int) $row->version,
    ];
}

function transact(object $args, Observation $obs): array
{
    $db = Register::resolveConnection();
    $mode = $args->mode;
    if (!in_array($mode, ['commit', 'rollback', 'inner_rollback', 'outer_rollback', 'after_error'], true)) {
        throw new InvalidArgumentException('unknown tx mode');
    }
    try {
        $db->transaction(function () use ($db, $args, $mode) {
            $row = insertOrder($args->record);
            if (in_array($mode, ['inner_rollback', 'outer_rollback'], true)) {
                try {
                    $db->transaction(function () use ($row, $mode) {
                        $row->version = 2;
                        if (!$row->save()) {
                            throw new RuntimeException('update rejected');
                        }
                        if ($mode === 'inner_rollback') {
                            throw new AbortProbe('inner');
                        }
                    });
                } catch (AbortProbe $e) {
                    if ($mode !== 'inner_rollback') {
                        throw $e;
                    }
                }
            }
            if (in_array($mode, ['rollback', 'outer_rollback'], true)) {
                throw new AbortProbe('outer');
            }
        });
    } catch (AbortProbe $e) {
        if ($e->getMessage() !== 'outer') {
            throw $e;
        }
    } catch (PostCommitError $e) {
        $obs->trace[] = 'callback_error';
    }
    if ($db->transactionLevel() !== 0 || $db->getPdo()->inTransaction()) {
        throw new LogicException('transaction remained open');
    }
    return ['row' => loadOrder($args->record->id), 'trace' => $obs->trace, 'native_events' => $obs->events];
}

function page(object $args, Observation $obs): array
{
    $query = OrderRow::query()->where('tenant', '=', $args->tenant);
    $total = (clone $query)->count();
    $query->with('lines')->orderBy('id')->limit($args->limit ?? 2)->offset($args->offset ?? 0);
    $sql = $query->toBase()->toSql();
    $bindings = $query->toBase()->getBindings();
    $items = [];
    foreach ($query->get() as $row) {
        $items[] = ['id' => (string) $row->id, 'version' => (int) $row->version, 'skus' => $row->lines->pluck('sku')->all()];
    }
    return compact('sql', 'bindings', 'total', 'items') + ['executed' => $obs->queries];
}

function cacheOp(Container $container, object $args): array
{
    $key = $args->key;
    if (!str_starts_with($key, 'm3:')) {
        throw new InvalidArgumentException('cache key must use m3:');
    }
    $packer = JsonPacker::class;
    if (($args->preserve_shape ?? false) === true) {
        require_once __DIR__ . '/ObjectJsonPacker.php';
        $packer = ObjectJsonPacker::class;
    }
    $cache = new RedisDriver($container, ['prefix' => '', 'packer' => $packer]);
    match ($args->op) {
        'set' => $cache->set($key, $args->value, $args->ttl ?? 0),
        'delete' => $cache->delete($key),
        'get' => null,
        default => throw new InvalidArgumentException('cache op'),
    };
    [$hit, $value] = $cache->fetch($key);
    $redis = $cache->getConnection();
    $raw = $redis->get($key);
    return ['hit' => $hit, 'value' => $value, 'ttl' => $redis->ttl($key), 'raw' => $raw === false ? null : $raw];
}

function versions(): array
{
    $packages = [];
    foreach (['database', 'db-connection', 'cache', 'pool', 'event', 'codec', 'di'] as $package) {
        $packages[$package] = Composer\InstalledVersions::getPrettyVersion('hyperf/' . $package);
    }
    if (!in_array('mysql', PDO::getAvailableDrivers(), true) || !extension_loaded('redis') ||
        !class_exists(Hyperf\Redis\RedisFactory::class)) {
        throw new LogicException('Missing M3 dependencies');
    }
    return ['php' => PHP_VERSION, 'swoole' => SWOOLE_VERSION, 'phpredis' => phpversion('redis'),
        'pdo_drivers' => PDO::getAvailableDrivers(), 'hyperf' => $packages,
        'hyperf_redis_source' => 'v3.2.9/src/redis (same pinned monorepo)'];
}

if(defined('M4_EMBED')) return;
$cmd = $argv[1] ?? '';
if ($cmd === 'serve') {
    require __DIR__ . '/http.php';
    serve(boot(null), (int) ($argv[2] ?? 19535));
    exit;
}
if ($cmd === 'schema') {
    $loader->addPsr4('Hyperf\\MigrationGenerator\\', getenv('HYPERF_PHP_HOME') . '/hyperf/src/migration-generator/src/');
    require __DIR__ . '/schema.php';
}
if ($cmd === 'model') {
    $loader->addPsr4('Hyperf\\ModelCache\\', getenv('HYPERF_PHP_HOME') . '/hyperf/src/model-cache/src/');
    require __DIR__ . '/model.php';
}
if ($cmd === 'pool') {
    require __DIR__ . '/pool.php';
}
$input = json_decode(stream_get_contents(STDIN) ?: '{}', false, 512, JSON_THROW_ON_ERROR);
$obs = new Observation($cmd === 'tx' && $input->mode === 'after_error');
$container = boot($obs);
$error = null;
$output = null;
Swoole\Coroutine\run(function () use (&$error, &$output, $cmd, $input, $obs, $container) {
    try {
        $output = match ($cmd) {
            'versions' => versions(),
            'pool' => poolProbe($obs),
            'model' => modelProbe($container,$obs),
            'schema' => schemaProbe($container),
            'read' => loadOrder($input->id),
            'write' => loadOrder((string) insertOrder($input)->id),
            'tx' => transact($input, $obs),
            'query' => page($input, $obs),
            'cache' => cacheOp($container, $input),
            default => throw new InvalidArgumentException('unsupported action'),
        };
    } catch (Throwable $e) {
        $error = $e;
    }
});
if ($error) {
    throw $error;
}
echo json_encode($output, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE), PHP_EOL;
