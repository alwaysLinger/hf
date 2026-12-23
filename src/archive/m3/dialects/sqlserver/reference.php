<?php
declare(strict_types=1);
use Hyperf\Database\Sqlsrv\SqlServerConnection;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Database\\Sqlsrv\\', "$home/hyperf/src/database-sqlserver/src", true);

// Capture only the driver boundary. Builder, grammar and ID processor are upstream.
final class Capture extends SqlServerConnection {
    public array $trace = [];
    public function insert(string $query, array $bindings = []): bool {
        $this->trace=['sql'=>$query,'params'=>array_values($bindings)];
        return true;
    }
    public function selectFromWriteConnection(string $query,array $bindings=[]):array {
        $this->trace['identity']=$query;
        return [['insertid'=>'42']];
    }
    public function getPdo() {
        return new class($this) {
            public function __construct(private Capture $db){}
            public function lastInsertId():string {
                $this->db->trace['identity']='PDO.lastInsertId';
                return '42';
            }
        };
    }
}
$results=[];
foreach (json_decode(file_get_contents(__DIR__.'/cases.json'),true,512,JSON_THROW_ON_ERROR) as $case){
    $db = new Capture(null,'','',['driver'=>'sqlsrv','odbc'=>$case['odbc']??false]);
    $q = $db->table('dbo.orders');
    if(isset($case['insert'])){
        $values=[];
        foreach($case['insert'] as [$key,$v]) $values[$key]=$v;
        $id=$q->insertGetId($values);
        $results[$case['name']]=$db->trace+['stub_id'=>$id];
        continue;
    }
    $q->select($case['columns']);
    foreach ($case['where']??[] as [$key,$op,$value]) $q->where($key,$op,$value);
    foreach ($case['order']??[] as $k) $q->orderBy($k,'desc');
    if (isset($case['offset'])) $q->offset($case['offset']);
    if (isset($case['limit'])) $q->limit($case['limit']);
    $results[$case['name']]=['sql'=>$q->toSql(),'params'=>$q->getBindings()];
}
echo json_encode($results,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE)."\n";
