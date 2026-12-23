<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Engine\Contract\Socket\SocketFactoryInterface;
use Hyperf\Engine\Socket\SocketFactory;
use Hyperf\Nsq\Message;
use Hyperf\Nsq\Nsq;
use Hyperf\Nsq\Pool\NsqPoolFactory;
use Hyperf\Nsq\Result;

$base=getenv('HYPERF_PHP_HOME');
$loader=require "$base/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Nsq\\',"$base/hyperf/src/nsq/src/");
define('BASE_PATH',__DIR__);
function emit(array $v):void{
    fwrite(STDOUT,json_encode($v, JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR)."\n");
    fflush(STDOUT);
}
[, $mode, $topic, $arg]=$argv;
Swoole\Coroutine\run(function()use($mode,$topic,$arg){
    $container=ApplicationContext::setContainer(new Container(new DefinitionSource([
        SocketFactoryInterface::class=>SocketFactory::class,
        Hyperf\Di\MethodDefinitionCollectorInterface::class=>Hyperf\Di\MethodDefinitionCollector::class,
    ])));
    $logger=new class extends Psr\Log\NullLogger implements StdoutLoggerInterface{
        public bool $observed=false;
        public function error(string|Stringable $message, array $context=[]): void{
            if(str_contains((string)$message,'fixture failure')){$this->observed=true;return;}
            fwrite(STDERR,$message."\n");
        }
    };
    $container->set(StdoutLoggerInterface::class,$logger);
    $container->set(ConfigInterface::class,new Config(['nsq'=>['default'=>[
        'host'=>'127.0.0.1','port'=>14150,'pool'=>['min_connections'=>1,'max_connections'=>1,'wait_timeout'=>2]
    ]]]));
    $client=new Nsq($container);
    try{
        if(in_array($mode,['pub','delay','multi'],true)){
            $data=json_decode($arg,false,512,JSON_THROW_ON_ERROR);
            $encode=fn($v)=>json_encode($v,JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR);
            $payload=$mode==='multi'?array_map($encode,$data):$encode($data);
            $ok=$client->publish($topic,$payload,$mode==='delay'?0.45:0.0,true);
            emit(['confirmed'=>$ok,'raw'=>$payload]);
            return;
        }
        $events=[];
        $client->subscribe($topic,$arg,function(Message $message)use(&$events,$mode,$client){
            $event=['id'=>$message->getMessageId(),'attempts'=>$message->getAttempts(),'raw'=>$message->getBody()];
            $events[]=$event;
            if($mode==='pause'){
                emit($event);
                Swoole\Coroutine::sleep(20);
                throw new RuntimeException('fixture pause timed out');
            }
            if($mode==='retry' && count($events)===1){return Result::REQUEUE;}
            $client->stopSubscribe();
            if($mode==='throw'){throw new RuntimeException('fixture failure');}
            return $mode==='drop'?Result::DROP:Result::ACK;
        });
        emit(['events'=>$events,'exception_logged'=>$logger->observed]);
    }finally{
        $container->get(NsqPoolFactory::class)->getPool('default')->flushAll();
        Hyperf\Coordinator\CoordinatorManager::until(Hyperf\Coordinator\Constants::WORKER_EXIT)->resume();
    }
});
