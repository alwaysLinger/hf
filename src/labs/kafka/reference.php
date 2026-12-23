<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Hyperf\Kafka\AbstractConsumer;
use Hyperf\Kafka\ConsumerManager;
use Hyperf\Kafka\Event\AfterConsume;
use Hyperf\Kafka\Producer;
use Hyperf\Kafka\Result;
use longlang\phpkafka\Consumer\ConsumeMessage;
use Psr\EventDispatcher\EventDispatcherInterface;
use Psr\Log\NullLogger;

$h=getenv('HYPERF_PHP_HOME');
require getenv('M4_KAFKA_HOME').'/vendor/autoload.php';
$l=require $h.'/root/vendor/autoload.php';
foreach (['Kafka','Process'] as $pkg) $l->addPsr4('Hyperf\\'.$pkg.'\\',$h.'/hyperf/src/'.strtolower($pkg).'/src/');

final class LabManager extends ConsumerManager {
    public function execute(AbstractConsumer $consumer): void {
        $this->createProcess($consumer)->handle();
    }
}
final class LabLogger extends NullLogger implements StdoutLoggerInterface {
    public function warning(string|Stringable $message, array $context = []):void{
        fwrite(STDERR,(string)$message."\n");
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
}
function emitOne(mixed $x):void{
    fwrite(STDOUT,json_encode($x,JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES)."\n");
    fflush(STDOUT);
}
final class LabConsumer extends AbstractConsumer {
    public int $seen=0;
    public function __construct(public int $count,public string $mode){}
    public function consume(ConsumeMessage $message): string {
        emitOne(['topic'=>$message->getTopic(),'key'=>$message->getKey(),'partition'=>$message->getPartition(),'body'=>json_decode($message->getValue(),false,512,JSON_THROW_ON_ERROR)]);
        ++$this->seen;
        if ($this->mode==='gate') {
            for($i=0;$i<800;$i++){
                if(is_file(getenv('M4_ACK_FILE')))return Result::ACK;
                Swoole\Coroutine::sleep(0.020);
            }
            throw new RuntimeException('lab gate timed out');
        }
        if ($this->seen===$this->count && $this->mode==='hold') {
            Swoole\Coroutine::sleep(24);
            throw new LogicException('controller did not interrupt');
        }
        return $this->mode==='requeue' ? Result::REQUEUE : Result::ACK;
    }
}

$cfg=require $h.'/hyperf/src/kafka/publish/kafka.php';
$cfg['default']=array_replace($cfg['default'],[
    'bootstrap_servers'=>['127.0.0.1:19092'],'client_id'=>'m4-php-lab',
    'auto_create_topic'=>false,'group_heartbeat'=>1,'session_timeout'=>3,'rebalance_timeout'=>8,
    'connect_timeout'=>4,'send_timeout'=>5,'recv_timeout'=>10,'consume_timeout'=>30,
]);
$config=new Config(['kafka'=>$cfg]);
$container=ApplicationContext::setContainer(new Container(new DefinitionSource([])));
$container->set(ConfigInterface::class,$config);
$container->set(StdoutLoggerInterface::class,new LabLogger());
$provider=new ListenerProvider();
$container->set(EventDispatcherInterface::class,new EventDispatcher($provider));
$producer=new Producer($config);
$container->set(Producer::class,$producer);

$mode=$argv[1];
$topic=$argv[2];
if (!str_starts_with($topic,'m4.')) throw new InvalidArgumentException('lab topic required');
if ($mode==='send') $data=json_decode(stream_get_contents(STDIN),false,512,JSON_THROW_ON_ERROR);
else $data=[];
Swoole\Coroutine\run(function() use ($argv,$mode,$topic,$data,$provider,$producer,$container) {
    if ($mode==='send') {
        try {
            foreach ($data as $r) {
                $producer->send($topic,json_encode($r,JSON_THROW_ON_ERROR|JSON_UNESCAPED_UNICODE|JSON_UNESCAPED_SLASHES),$r->order_id,[],$r->partition ?? null);
                emitOne(['topic'=>$topic,'key'=>$r->order_id,'partition'=>$r->partition ?? null,'body'=>$r]);
            }
        } finally {
            CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
        }
        return;
    }
    if ($mode!=='consume') throw new InvalidArgumentException('unknown mode');
    $consumer=new LabConsumer((int)$argv[4],$argv[5]??'ack');
    $consumer->setTopic($topic);
    $consumer->setGroupId($argv[3]);
    $consumer->setAutoCommit(false);
    $provider->on(AfterConsume::class,static function(AfterConsume $e) use ($consumer){
        if ($consumer->seen >= $consumer->count) CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    });
    (new LabManager($container))->execute($consumer);
    if ($consumer->seen!==$consumer->count) throw new LogicException('unexpected delivery count');
});

