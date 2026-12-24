<?php
declare(strict_types=1);

use Hyperf\Context\ApplicationContext;
use Hyperf\Database\ConnectionResolver;
use Hyperf\Database\Model\Events\Event;
use Hyperf\Database\Model\Model;
use Hyperf\Database\Model\Register;
use Hyperf\Database\MySqlConnection;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Paginator\\', "$home/hyperf/src/paginator/src/");
$deps = (new Hyperf\Paginator\ConfigProvider())()['dependencies'];
ApplicationContext::setContainer(new Container(new DefinitionSource($deps)));
$pdo = new PDO('mysql:host=127.0.0.1;port=13306;dbname=m3test;charset=utf8mb4', 'm3', 'm3test');
$pdo->exec('CREATE TEMPORARY TABLE m10_dirty (id BIGINT PRIMARY KEY, title VARCHAR(20), parent_id INT NOT NULL)');
Register::setConnectionResolver(new ConnectionResolver(['default' => new MySqlConnection($pdo, 'm3test')]));
final class Entry extends Model
{
    protected ?string $table = 'm10_dirty';
    protected array $fillable = ['id', 'title', 'parent_id'];
    public bool $timestamps = false;
    public bool $incrementing = false;
}
$log = [];
$events = new ListenerProvider();
$events->on(Event::class, static function (Event $e) use (&$log): void {
    if (!in_array($e->getMethod(), ['booting', 'booted'], true)) {
        $log[] = $e->getMethod();
    }
});
Register::setEventDispatcher(new EventDispatcher($events));

$entry = new Entry(['id' => 1, 'title' => 'original', 'parent_id' => 10]);
$entry->save();
// Simulate an independent change after this object's original snapshot.
$pdo->exec('UPDATE m10_dirty SET parent_id = 20 WHERE id = 1');
$log = [];
$entry->save();
$entry->title = '中文';
$dirty = array_keys($entry->getDirty());
$entry->save();
[$title, $parent] = $pdo->query('SELECT title, parent_id FROM m10_dirty WHERE id = 1')->fetch(PDO::FETCH_NUM);
echo json_encode(compact('dirty', 'log', 'title', 'parent'), JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR), PHP_EOL;
