<?php
declare(strict_types=1);
use Hyperf\Database\SQLite\Connectors\SQLiteConnector;
use Hyperf\Database\SQLite\SQLiteConnection;
use Composer\InstalledVersions;
define('BASE_PATH', getenv('HYPERF_PHP_HOME') . '/root');
require BASE_PATH . '/vendor/autoload.php';

function db(string $file): SQLiteConnection
{
    $config = ['database' => $file, 'driver' => 'sqlite'];
    $db = new SQLiteConnection((new SQLiteConnector())->connect($config), $file, '', $config);
    $db->statement('PRAGMA busy_timeout=35');
    return $db;
}

function rows(SQLiteConnection $db): array
{
    return $db->select('SELECT id, title, note FROM orders ORDER BY id');
}

[$script, $action, $file] = $argv;
if ($action === 'read') {
    echo json_encode(rows(db($file)), JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE);
    exit(0);
}

$probe = [];
$a = db(':memory:');
$b = db(':memory:');
$a->statement('CREATE TABLE only_here(id INTEGER PRIMARY KEY)');
$exists = "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='only_here'";
$probe['memory_tables'] = [$a->scalar($exists), $b->scalar($exists)];
try {
    db($file);
    $probe['missing_refused'] = false;
} catch (InvalidArgumentException $e) {
    $probe['missing_refused'] = !file_exists($file);
}
if (!touch($file)) {
    throw new RuntimeException('Cannot create database');
}
$one = db($file);
$other = db($file);
$one->statement('CREATE TABLE orders(id INTEGER PRIMARY KEY, title TEXT NOT NULL, note TEXT NULL)');
$one->table('orders')->insert(['id' => 1, 'title' => '订购 O\'Neil', 'note' => null]);
$one->beginTransaction();
$one->statement('ALTER TABLE orders ADD COLUMN scratch TEXT');
$one->table('orders')->insert(['id'=>9,'title'=>'discard','note'=>'discard']);
$cols = 'SELECT count(*) FROM pragma_table_info(\'orders\')';
$probe['during_ddl'] = [$one->scalar($cols), $one->table('orders')->count()];
$one->rollBack();
$probe['after_ddl'] = [$one->scalar($cols), $one->table('orders')->count()];
$one->beginTransaction();
$one->update('UPDATE orders SET note = ? WHERE id = ?', ['not_visible', 1]);
$probe['other_reads'] = rows($other);
try {
    $other->table('orders')->insert(['id'=>2, 'title'=>'blocked', 'note'=>'']);
    throw new RuntimeException('Lock not observed');
} catch (PDOException $e) {
    $while = $e;
    while ($while->getPrevious() instanceof PDOException) {
        $while = $while->getPrevious();
    }
    $probe['busy_code'] = $while->errorInfo[1] ?? null;
}
$one->rollBack();
$other->table('orders')->insert(['id'=>2, 'title'=>'second', 'note'=>'']);
$probe['after_retry'] = rows($one);
echo json_encode([
    'php' => PHP_VERSION,
    'hyperf' => InstalledVersions::getPrettyVersion('hyperf/database-sqlite'),
    'sqlite' => $one->scalar('SELECT sqlite_version()'),
    'cases' => $probe,
], JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE | JSON_PRETTY_PRINT);
