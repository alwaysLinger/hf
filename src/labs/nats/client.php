<?php
declare(strict_types=1);

use Hyperf\Nats\Connection;
use Hyperf\Nats\ConnectionOptions;
use Hyperf\Nats\EncodedConnection;
use Hyperf\Nats\Encoders\JSONEncoder;
use Hyperf\Nats\Message;
$base=getenv('HYPERF_PHP_HOME');
$loader=require "$base/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Nats\\',"$base/hyperf/src/nats/src/");
require_once "$base/hyperf/src/nats/src/Functions.php";
function emit(array $v):void{
    fwrite(STDOUT,json_encode($v, JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR)."\n");
    fflush(STDOUT);
}
function barrier(Connection $client):void{
    $client->ping();
    do{$reply=fgets($client->getStreamSocket());}while($reply==="\r\n");
    if($reply!=="PONG\r\n")throw new RuntimeException('nats flush failed: '.(string)$reply);
}
[, $op,$topic,$arg]=$argv;
$o=new ConnectionOptions(['host'=>'127.0.0.1','port'=>14222,'reconnect'=>false]);
$client=$op==='encoded'?new EncodedConnection($o,new JSONEncoder()):new Connection($o);
$client->connect(6);
try{
    if($op==='queue'){
        $seen=[];$done=false;
        $client->queueSubscribe($topic,'order_workers',function(Message $m)use(&$seen){$seen[]=['raw'=>$m->getBody()];});
        $client->subscribe($topic.'.end',function()use(&$done){$done=true;});
        barrier($client);
        emit(['ready'=>true]);
        while(!$done){if($client->wait(1)===null)throw new RuntimeException('missing end marker');}
        emit(['seen'=>$seen]);
    }elseif($op==='pub'){
        $body=json_encode(json_decode($arg,false,512,JSON_THROW_ON_ERROR),JSON_UNESCAPED_UNICODE|JSON_THROW_ON_ERROR);
        $client->publish($topic,$body);
        barrier($client);
        emit(['raw'=>$body]);
    }elseif($op==='request'){
        $client->request($topic,$arg,fn(Message $m)=>emit(['reply'=>$m->getBody()]));
    }elseif($op==='jspub'){
        // This is a native NATS request. The server supplies the JetStream PubAck.
        $client->request($topic,$arg,fn(Message $m)=>emit(['raw'=>$arg,'ack'=>json_decode($m->getBody(),true,512,JSON_THROW_ON_ERROR)]));
    }elseif($op==='pull'||$op==='pause'){
        // Explicit protocol adapter for a prepared, durable pull consumer.
        $client->request('$JS.API.CONSUMER.MSG.NEXT.M4.'.$topic,'{"batch":1,"expires":4000000000}',function(Message $m)use($op){
            $parts=explode('.',$m->getSubject());
            if(count($parts)!==9||$parts[0]!=='$JS'||$parts[1]!=='ACK')throw new RuntimeException('Unexpected acknowledgement subject '.$m->getSubject());
            $seen=['raw'=>$m->getBody(),'delivered'=>(int)$parts[4],'seq'=>(int)$parts[5]];
            if($op==='pause'){
                emit($seen);sleep(20);throw new RuntimeException('kill timeout');
            }
            $m->reply('+ACK');
            emit($seen);
        });
        if($op==='pull')barrier($client);
    }else{
        $seen=[];
        $fn=function(Message $m)use($op,&$seen){
            $v=['raw'=>$m->getBody()];
            if($op==='echo')$m->reply($m->getBody());
            if($op==='encoded'){
                $v['payload']=$m->getPayload();
                $v['object_mode']=json_decode($m->getBody(),false,512,JSON_THROW_ON_ERROR);
            }
            $seen[]=$v;
        };
        $client->subscribe($topic,$fn);
        barrier($client);
        emit(['ready'=>true]);
        $client->wait((int)$arg);
        if(count($seen)!==(int)$arg)throw new RuntimeException('receive timeout');
        if($op==='echo')barrier($client);
        emit(['seen'=>$seen]);
    }
}finally{$client->close();}
