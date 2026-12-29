<?php
declare(strict_types=1);

use Hyperf\Context\ApplicationContext;
use Hyperf\Database\ConnectionResolver;
use Hyperf\Database\Model\Events\Event;
use Hyperf\Database\Model\Model;
use Hyperf\Database\Model\Register;
use Hyperf\Database\Model\SoftDeletes;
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
$pdo->exec('CREATE TEMPORARY TABLE m9_events (id BIGINT PRIMARY KEY, title VARCHAR(20), deleted_at DATETIME NULL)');
Register::setConnectionResolver(new ConnectionResolver(['default' => new MySqlConnection($pdo, 'm3test')]));
final class Entry extends Model
{
    use SoftDeletes;

    protected ?string $table = 'm9_events';
    protected array $fillable = ['id', 'title'];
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
$entry = new Entry(['id'=>1, 'title'=>'original']);
$entry->save();
$entry->title = 'updated';
$entry->save();
$entry->delete();
$hidden = Entry::query()->count() === 0;
$entry->restore();
$visible = Entry::query()->count() === 1;
echo json_encode(compact('log', 'hidden', 'visible'), JSON_THROW_ON_ERROR), PHP_EOL;
