<?php
declare(strict_types=1);

use Hyperf\Context\ApplicationContext;
use Hyperf\Database\ConnectionResolver;
use Hyperf\Database\Model\Events\Created;
use Hyperf\Database\Model\Events\Updated;
use Hyperf\Database\Model\Model;
use Hyperf\Database\Model\Register;
use Hyperf\Database\MySqlConnection;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Hyperf\ModelListener\AbstractListener;
use Hyperf\ModelListener\Annotation\ModelListener;
use Hyperf\ModelListener\Collector\ListenerCollector;

$home = getenv('HYPERF_PHP_HOME');
$loader = require $home . '/root/vendor/autoload.php';
$loader->addPsr4('Hyperf\\Paginator\\', $home . '/hyperf/src/paginator/src/');
$deps = (new Hyperf\Paginator\ConfigProvider())()['dependencies'];
$container = ApplicationContext::setContainer(new Container(new DefinitionSource($deps)));
$dsn = 'mysql:host=127.0.0.1;port=13306;dbname=m3test;charset=utf8mb4';
$pdo = new PDO($dsn, 'm3', 'm3test', [PDO::ATTR_EMULATE_PREPARES => false]);
$db = new MySqlConnection($pdo, 'm3test');
Register::setConnectionResolver(new ConnectionResolver(['default' => $db]));
$provider = new ListenerProvider();
foreach ((new Hyperf\ModelListener\ConfigProvider())()['listeners'] as $class => $priority) {
    if (is_int($class)) {
        $class = $priority;
        $priority = 0;
    }
    $listener = $container->get($class);
    foreach ($listener->listen() as $name) {
        $provider->on($name, [$listener, 'process'], $priority);
    }
}
Register::setEventDispatcher(new EventDispatcher($provider));
final class Item extends Model
{
    protected ?string $table = 'm3_orm_items';
    protected array $fillable = ['id', 'qty'];
    public bool $timestamps = false;
    public bool $incrementing = false;
    public static array $log = [];
    public function created(Created $event): void { self::$log[] = 'hook.created'; }
    public function updated(Updated $event): void { self::$log[] = 'hook.updated'; }
}
#[ModelListener(models: [Item::class])]
final class StockListener extends AbstractListener
{
    public function created(Created $event): void { Item::$log[] = 'listener.created'; }
    public function updated(Updated $event): void { Item::$log[] = 'listener.updated'; }
}
$attribute = (new ReflectionClass(StockListener::class))->getAttributes(ModelListener::class)[0]->newInstance();
$attribute->collectClass(StockListener::class);
$attribute->collectClass(StockListener::class);
$registered = ListenerCollector::getListenersForModel(Item::class);
$pdo->exec('CREATE TEMPORARY TABLE m3_orm_items(id INT PRIMARY KEY, qty INT)');
$item = new Item(['id' => 1, 'qty' => 10]);
$item->save();
$insert = Item::$log;
Item::$log = [];
$item->qty = 11;
$item->save();
$update = Item::$log;
Item::$log = [];
$count = Item::query()->where('id', 1)->update(['qty' => 12]);
$bulk = Item::$log;
$pdo->exec('INSERT INTO m3_orm_items VALUES (4,40),(3,30),(5,50),(2,20)');
$pages = [];
foreach ([[0,1], [0,2], [0,3], [0,4], [99,1]] as [$min,$page]) {
    $p = Item::query()->where('id', '>', $min)->orderBy('id')->paginate(2, ['id', 'qty'], 'page', $page);
    $pages[] = $p->toArray() + ['has_more' => $p->hasMorePages()];
}
$source = [];
foreach (['paginator/src/LengthAwarePaginator.php', 'paginator/src/AbstractPaginator.php',
    'model-listener/src/Listener/ModelEventListener.php','model-listener/src/Listener/ModelHookEventListener.php',
    'model-listener/src/Annotation/ModelListener.php', 'model-listener/src/Collector/ListenerCollector.php'] as $file) {
    $source[$file] = hash_file('sha256', "$home/hyperf/src/$file");
}
echo json_encode([
    'php' => PHP_VERSION, 'mysql' => $pdo->getAttribute(PDO::ATTR_SERVER_VERSION),
    'listener' => Composer\InstalledVersions::getPrettyVersion('hyperf/model-listener'),
    'registered' => $registered, 'source_sha256' => $source,
    'result' => ['registrations' => count($registered)] + compact('insert', 'update', 'bulk', 'count', 'pages'),
], JSON_THROW_ON_ERROR | JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), PHP_EOL;
