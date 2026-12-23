<?php
declare(strict_types=1);
use Hyperf\Database\PgSQL\PostgreSqlConnection;
use Hyperf\Database\PgSQL\Connectors\PostgresConnector;
use Composer\InstalledVersions;
define('BASE_PATH', getenv('HYPERF_PHP_HOME') . '/root');
$autoload = require BASE_PATH . '/vendor/autoload.php';
$autoload->addPsr4('Hyperf\\Database\\PgSQL\\', dirname(BASE_PATH).'/hyperf/src/database-pgsql/src/');

function db(string $timezone): PostgreSqlConnection
{
    $config=['driver'=>'pgsql', 'database'=>'postgres', 'host'=>'127.0.0.1', 'port'=>15432,
        'username'=>getenv('PGUSER'), 'password'=>getenv('PGPASSWORD'), 'sslmode'=>'disable',
        'timezone'=>$timezone,'charset'=>'utf8', 'options'=>[PDO::ATTR_EMULATE_PREPARES=>false]];
    $pdo=(new PostgresConnector())->connect($config);
    return new PostgreSqlConnection($pdo,'postgres','',$config);
}
$one=db('UTC');
$other=db('Asia/Shanghai');
$fields="id, title, note, price::text AS price, to_char(placed_at, 'YYYY-MM-DD HH24:MI:SS.USOF') AS local_time, jsonb_typeof(meta->'e') AS kind";
if ($argv[1] === 'read') {
    echo json_encode($one->select("SELECT $fields FROM go_orders ORDER BY id"), JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE);
    exit(0);
}
$probe=[];
$one->statement(file_get_contents(__DIR__.'/schema.sql'));
$input=['title'=>"订购 O'Neil",'note'=>null,'price'=>'12345678901234.5600','placed_at'=>'2026-12-24T01:02:03.123456+08:00','meta'=>'{"e":{}}'];
$probe['returning']=$one->table('php_orders')->insertGetId($input);
$probe['utc']=$one->select("SELECT $fields FROM php_orders ORDER BY id");
$probe['shanghai']=$other->select("SELECT $fields FROM php_orders ORDER BY id");
$one->beginTransaction();
$probe['isolation']=$one->scalar('SHOW transaction_isolation');
$one->update('UPDATE php_orders SET note = ? WHERE id = 1', ['outer']);
$q='SELECT note FROM php_orders WHERE id=1';
$probe['uncommitted']=[$one->scalar($q),$other->scalar($q)];
$one->beginTransaction();
$one->update('UPDATE php_orders SET note = ? WHERE id = 1', ['inner']);
$probe['nested']=$one->scalar($q);
$one->rollBack();
$probe['after_savepoint']=$one->scalar($q);
$one->commit();
$probe['other_after_commit']=$other->scalar($q);
$one->beginTransaction();
$probe['rolled_back_id']=$one->table('php_orders')->insertGetId($input);
$one->rollBack();
$probe['rows_after_rollback']=$other->table('php_orders')->count();
$probe['next_id']=$one->table('php_orders')->insertGetId($input);
$probe['final']=$one->select("SELECT $fields FROM php_orders ORDER BY id");
echo json_encode(['php'=>PHP_VERSION,'hyperf_database'=>InstalledVersions::getPrettyVersion('hyperf/database'),
    'postgres'=>$one->scalar('SHOW server_version'),'connector_sha256'=>hash_file('sha256',(new ReflectionClass(PostgresConnector::class))->getFileName()),
    'cases'=>$probe], JSON_PRETTY_PRINT|JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR);
