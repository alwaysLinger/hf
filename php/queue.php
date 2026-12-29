<?php
declare(strict_types=1);
use Hyperf\AsyncQueue\{Job,JobMessage,Result};
use Hyperf\AsyncQueue\Driver\RedisDriver;
use Hyperf\Contract\PackerInterface;
use Hyperf\Database\Model\Register;
use Hyperf\Redis\RedisProxy;
use Hyperf\Redis\Pool\PoolFactory;

define('M4_EMBED',true);
require __DIR__.'/reference.php';
$loader->addPsr4('Hyperf\\AsyncQueue\\',getenv('HYPERF_PHP_HOME').'/hyperf/src/async-queue/src/');
function pauseAt(string $name):void{
    if(getenv('M4_PAUSE')===$name){
        echo json_encode(['checkpoint'=>$name]),PHP_EOL;
        fflush(STDOUT);
        sleep(10);
        throw new RuntimeException('controller timeout');
    }
}
// This proxy only inserts a test barrier after the real list pop and before ZADD.
final class Gate extends RedisProxy{
    public function __call(string $name,array $arguments):mixed{
        $v=parent::__call($name,$arguments);
        if(strtolower($name)==='brpop'&&is_array($v)) pauseAt('pop_gap');
        return $v;
    }
}
final class Harness extends RedisDriver{
    public function gate(PoolFactory $f):void{$this->redis=new Gate($f,'default');}
    public function one():string{
        [$data,$m]=$this->pop();
        if($data===false)return 'empty';
        pauseAt('reserved');
        $this->getCallback($data,$m)();
        return OrderChanged::$state;
    }
}
final class OrderChanged extends Job{
    public static string $state='none';
    public static ?string $lastError=null;
    public function __construct(public array $event){$this->setMaxAttempts(2);}
    public function handle(){
        $mode=getenv('M4_HANDLE')?:'ok';
        if($mode==='fail'){self::$state='exception';throw new RuntimeException('controlled error');}
        if(in_array($mode,['retry','requeue','drop'],true)){self::$state=$mode;return Result::from($mode);}
        $e=$this->event;
        $db=Register::resolveConnection();
        self::$state=$db->transaction(function()use($db,$e){
            $existing=$db->table('m4_outbox')->where('event_id',$e['event_id'])->lockForUpdate()->first();
            if(!$existing || (string)$existing->order_id!==$e['order_id'] || $existing->tenant!==$e['tenant'] ||
               (int)$existing->version!==$e['version'] || (string)$existing->amount!==$e['amount'] || $existing->note!==$e['note'])throw new DomainException('mismatch');
            if($db->table('m4_inbox')->where('event_id',$e['event_id'])->lockForUpdate()->first()!==null)return 'duplicate';
            $db->table('m4_inbox')->insert(array_intersect_key($e,array_flip(['event_id','order_id','version'])));
            pauseAt('after_inbox');
            $db->statement('INSERT INTO m4_projection(order_id,tenant,version,amount,effects) VALUES(?,?,0,0,0) ON DUPLICATE KEY UPDATE order_id=order_id',[$e['order_id'],$e['tenant']]);
            $n=$db->update('UPDATE m4_projection SET version=?,amount=?,effects=effects+1 WHERE order_id=? AND tenant=? AND version<?',[$e['version'],$e['amount'],$e['order_id'],$e['tenant'],$e['version']]);
            return $n?'applied':'stale';
        });
        pauseAt('before_ack');
        return Result::ACK;
    }
    public function fail(Throwable $e):void{self::$state='failed:'.get_class($e);self::$lastError=str_replace(getenv('HYPERF_PHP_HOME'),'PHP_HOME',$e->getMessage());}
}
final class V1 implements PackerInterface{
    public function pack($data):string{
        $a=$data->job()->event;
        $a['attempts']=$data->getAttempts();
        return json_encode($a,JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE);
    }
    public function unpack(string $data):mixed{
        $a=json_decode($data,true,16,JSON_THROW_ON_ERROR);
        $keys=['v','type','event_id','order_id','tenant','version','amount','note','delivery','attempts'];
        if(!is_array($a)||count($a)!==count($keys)||array_diff($keys,array_keys($a))||$a['v']!==1||
           $a['type']!=='order.changed'||!is_string($a['order_id'])||!preg_match('/^[1-9][0-9]{0,19}$/D',$a['order_id'])||
           !is_int($a['version'])||$a['version']<1||$a['event_id']!=='order:'.$a['order_id'].':'.$a['version']||
           !is_int($a['attempts'])||$a['attempts']<0||$a['attempts']>2||!is_string($a['delivery'])||!preg_match('/^[a-f0-9]{32}$/D',$a['delivery'])){
            throw new UnexpectedValueException('unknown envelope');
        }
        $m=new JobMessage(new OrderChanged($a));
        for($i=0;$i<$a['attempts'];$i++)$m->attempts();
        return $m;
    }
}
function fixture(string $cmd,string $id,string $arg):mixed{
    $container=boot(new Observation(false));
    $conf=['channel'=>'m4:{orders}','packer'=>V1::class,'timeout'=>1,'handle_timeout'=>3,'retry_seconds'=>[1,2]];
    $q=new Harness($container,$conf);
    if(getenv('M4_PAUSE')==='pop_gap')$q->gate($container->get(PoolFactory::class));
    if($cmd==='native'){
        unset($conf['packer']);$conf['channel']='m4:{native}';
        $native=new Harness($container,$conf);
        $native->push(new OrderChanged(['id'=>'1']));
        [$raw,$message]=$native->pop();$native->ack($raw);
        $conf['retry_seconds']=0;
        $native=new Harness($container,$conf);
        $rows=[];
        foreach(['retry','requeue','fail'] as $mode){
            putenv("M4_HANDLE=".$mode);
            OrderChanged::$lastError=null;
            $native->push(new OrderChanged(['id'=>'native']));
            $results=[];
            for($i=0;$i<($mode==='requeue'?1:3);$i++)$results[]=['job'=>$native->one(),'info'=>$native->info()];
            $rows[$mode]=['results'=>$results,'error'=>OrderChanged::$lastError];
            $native->flush('failed');
        }
        putenv('M4_HANDLE');
        $job=new OrderChanged(['id'=>'twin']);
        $native->push($job);$native->push($job);
        [$a]=$native->pop();[$b]=$native->pop();
        $twins=['same'=>$a===$b,'acks'=>[$native->ack($a),$native->ack($b)]];
        return ['same_payload'=>$twins,'return_modes'=>$rows,'prefix'=>substr($raw,0,39),'json'=>json_validate($raw),'class'=>get_class($message)];
    }
    if($cmd==='apply'){
        $msg=(new V1())->unpack(stream_get_contents(STDIN));
        $msg->job()->handle();return OrderChanged::$state;
    }
    if($cmd==='one')return $q->one();
    if($cmd==='reload')return $q->reload($id);
    if($cmd!=='relay')throw new InvalidArgumentException('bad action');
    $db=Register::resolveConnection();
    return $db->transaction(function()use($db,$id,$q,$arg){
        $query=$db->table('m4_outbox')->where('event_id',$id);
        $row=(clone $query)->lockForUpdate()->first();
        if(!$row)throw new RuntimeException('missing event');
        if((int)$row->published>0)return 'already_published';
        if($db->table('m4_inbox')->where('event_id',$id)->exists()){$query->update(['published'=>1]);return 'already_applied';}
        $e=['v'=>1,'type'=>'order.changed','event_id'=>$id,'order_id'=>(string)$row->order_id,'version'=>(int)$row->version,'tenant'=>$row->tenant,'amount'=>(string)$row->amount,'note'=>$row->note,'delivery'=>bin2hex(random_bytes(16))];
        pauseAt('before_push');
        if(!$q->push(new OrderChanged($e),(int)$arg))throw new RuntimeException('push failed');
        pauseAt('after_push');
        $query->update(['published'=>1]);
        return 'published';
    });
}
$error=null;
Swoole\Coroutine\run(function()use(&$error,$argv){
    try{echo json_encode(fixture($argv[1],$argv[2]??'',$argv[3]??''),JSON_THROW_ON_ERROR),PHP_EOL;}
    catch(Throwable $e){$error=$e;}
});
if($error)throw $error;

