<?php
declare(strict_types=1);
use Hyperf\Amqp\ConnectionFactory;
use Hyperf\Amqp\Consumer;
use Hyperf\Amqp\Producer;
use Hyperf\Amqp\Message\ProducerMessage;
use Hyperf\Amqp\Message\ConsumerMessage;
use Hyperf\Amqp\Builder\QueueBuilder;
use Hyperf\Amqp\Result;
use Hyperf\Amqp\ConfigProvider;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Context\ApplicationContext;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Coordinator\Constants;
use Hyperf\Process\ProcessManager;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Config\Config;
use PhpAmqpLib\Message\AMQPMessage;
use PhpAmqpLib\Wire\AMQPTable;
use Psr\Log\NullLogger;
$root = getenv('HYPERF_PHP_HOME');
define('BASE_PATH', __DIR__);
require getenv('M4_RABBIT_HOME') . '/prof/vendor/autoload.php';
$loader = require $root . '/root/vendor/autoload.php';
$loader->addPsr4('Hyperf\\Amqp\\', $root . '/hyperf/src/amqp/src/');
$loader->addPsr4('Hyperf\\Process\\', $root . '/hyperf/src/process/src/');

function emitResult(array $record): void {
    echo json_encode($record,JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR),PHP_EOL;
    fflush(STDOUT);
}
class Change extends ProducerMessage {}
class Receive extends ConsumerMessage {
    public ?array $seen = null;
    public function __construct(private string $mode) {
        $this->setPoolName('default')->setExchange('hf4.topic')->setQueue('hf4.main')
             ->setRoutingKey('order.changed')->setMaxConsumption(1)->setWaitTimeout(1);
        $this->requeue = $mode !== 'nack_final';
    }
    public function getQueueBuilder(): QueueBuilder {
        return parent::getQueueBuilder()->setArguments(new AMQPTable([
            'x-dead-letter-exchange'=>'hf4.dlx','x-dead-letter-routing-key'=>'dead'
        ]));
    }
    public function consumeMessage($data, AMQPMessage $m): Result {
        $this->seen = ['consumer'=>'php','disposition'=>$this->mode,'event'=>$data,
            'redelivered'=>$m->isRedelivered(),'content_type'=>$m->get('content_type'),
            'delivery_mode'=>$m->get('delivery_mode'),'raw'=>$m->getBody()];
        if ($this->mode === 'gate') {
            emitResult($this->seen);
            for($i=0;$i<800;$i++){
                if(is_file(getenv('M4_ACK_FILE')))return Result::ACK;
                Swoole\Coroutine::sleep(0.020);
            }
            throw new RuntimeException('lab gate timed out');
        }
        if ($this->mode === 'hold') {
            emitResult($this->seen);
            Swoole\Coroutine::sleep(30);
            throw new RuntimeException('parent did not stop the child');
        }
        return match ($this->mode) {
            'ack' => Result::ACK,
            'requeue' => Result::REQUEUE,
            'nack','nack_final' => Result::NACK,
            'drop' => Result::DROP,
            'throw' => throw new DomainException('controlled handler error'),
        };
    }
}
$cmd=$argv[1]??'';
$mode=$argv[2]??'';
$input=stream_get_contents(STDIN);
$pass=getenv('M4_RABBIT_PASSWORD');
if (!is_string($pass) || strlen($pass)!==36) throw new RuntimeException('run with isolated lab');
$defaults=(new ConfigProvider())()['dependencies'];
$c=ApplicationContext::setContainer(new Container(new DefinitionSource($defaults)));
$c->set(ConfigInterface::class,new Config(['amqp'=>['default'=>[
    'host'=>'127.0.0.1','port'=>15672,'user'=>'hf4','password'=>$pass,
    'pool'=>['connections'=>1], 'params'=>['heartbeat'=>4,'read_write_timeout'=>10,'channel_rpc_timeout'=>5],
]]]));
$log=new class extends NullLogger implements StdoutLoggerInterface {};
$c->set(StdoutLoggerInterface::class,$log);
$err=null;
Swoole\Coroutine\run(function()use($c,$log,$cmd,$mode,$input,&$err){
    try {
        $factory=new ConnectionFactory($c);
        ProcessManager::setRunning(true);
        if ($cmd==='publish') {
            $msg=(new Change())->setExchange('hf4.topic')->setRoutingKey($mode==='unrouted'?'missing':'order.changed')
                ->setPayload(json_decode($input,false,512,JSON_THROW_ON_ERROR));
            $ok=(new Producer($c,$factory))->produce($msg,true,5);
            emitResult(['producer'=>'php','confirmed'=>$ok,'raw'=>$msg->payload(),'properties'=>$msg->getProperties(),'routing_key'=>$msg->getRoutingKey()]);
        } elseif ($cmd==='consume') {
            $msg=new Receive($mode);
            (new Consumer($c,$factory,$log))->consume($msg);
            if ($msg->seen===null)throw new RuntimeException('no delivery');
            emitResult($msg->seen);
        } else throw new InvalidArgumentException('bad command');
    } catch(Throwable $e) { $err=$e; }
    finally {
        ProcessManager::setRunning(false);
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
});
if ($err)throw $err;

