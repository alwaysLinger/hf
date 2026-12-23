<?php
declare(strict_types=1);
use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\DB\DB;
use Hyperf\DB\Pool\PoolFactory;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Psr\Log\NullLogger;
define('BASE_PATH',__DIR__);
$home=getenv('HYPERF_PHP_HOME');
$loader=require "$home/root/vendor/autoload.php";
$dir="$home/hyperf/src/db/src";
$loader->addPsr4('Hyperf\\DB\\', $dir, true);
if (realpath((new ReflectionClass(DB::class))->getFileName()) !== realpath("$dir/DB.php")) throw new RuntimeException('unexpected DB source');
$c=ApplicationContext::setContainer(new Container(new DefinitionSource([])));
$c->set(ConfigInterface::class,new Config(['db'=>['default'=>[
    'driver'=>'mysql','host'=>'127.0.0.1','port'=>13306,'username'=>'m3','password'=>'m3test','database'=>'m3test',
    'pool'=>['min_connections'=>1,'max_connections'=>2,'wait_timeout'=>2.0],
]]]));
$c->set(StdoutLoggerInterface::class,new class extends NullLogger implements StdoutLoggerInterface{});
$name=getenv('M3_LIGHT_TABLE');
if (!preg_match('/^m3_light_[a-f0-9]{16}$/D',$name)) throw new RuntimeException('unexpected test table');
$mode=$argv[1]??'test';
Swoole\Coroutine\run(function() use ($name,$mode,$c){
    $db=new DB(new PoolFactory($c));
    $read="SELECT id,note,amount,label FROM $name ORDER BY id";
    if($mode==='drop'){$db->execute("DROP TABLE $name");return;}
    if($mode==='read'){$r=$db->query($read);}
    else {
        $db->execute("CREATE TABLE $name (id INT PRIMARY KEY AUTO_INCREMENT,note VARCHAR(40) NULL,amount DECIMAL(20,4) NOT NULL,label VARCHAR(50) NOT NULL) ENGINE=InnoDB");
        $r['insert_id']=$db->insert("INSERT INTO $name(note,amount,label) VALUES(?,?,?)",[null,'12345678901234.5600',"中文 O'Neil"]);
        $r['initial']=$db->fetch("SELECT id,note,amount,label FROM $name WHERE id=?",[1]);
        $db->beginTransaction();
        $id=$db->fetch('SELECT CONNECTION_ID() cid')['cid'];
        $r['affected']=$db->execute("UPDATE $name SET note=? WHERE id=?",['rollback',1]);
        $r['inside']=$db->fetch("SELECT note FROM $name WHERE id=?",[1])['note'];
        $r['same_connection']=$db->fetch('SELECT CONNECTION_ID() cid')['cid']===$id;
        $db->rollBack();
        $r['after_rollback']=$db->fetch("SELECT note FROM $name WHERE id=?",[1])['note'];
        $db->beginTransaction();
        $db->execute("UPDATE $name SET label=? WHERE id=?",['committed',1]);
        $db->insert("INSERT INTO $name(note,amount,label) VALUES(?,?,?)",['','0.0000','empty']);
        $db->commit();
        $r['missing']=$db->fetch("SELECT id FROM $name WHERE id=?",[999]);
        $r['rows']=$db->query($read);
    }
    echo json_encode($r,JSON_THROW_ON_ERROR|JSON_PRETTY_PRINT|JSON_UNESCAPED_UNICODE)."\n";
});
