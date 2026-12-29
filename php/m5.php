<?php
declare(strict_types=1);

use Hyperf\Context\ApplicationContext;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Engine\Contract\Socket\SocketFactoryInterface;
use Hyperf\Engine\Socket\SocketFactory;
use Hyperf\JsonRpc\DataFormatter;
use Hyperf\JsonRpc\JsonRpcTransporter;
use Hyperf\JsonRpc\Packer\JsonLengthPacker;
use Hyperf\JsonRpc\PathGenerator;
use Hyperf\LoadBalancer\Node;
use Hyperf\Rpc\Context;
use Hyperf\Rpc\ErrorResponse;
use Hyperf\Rpc\Request;
use Hyperf\Rpc\Response;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Rpc'=>'rpc','JsonRpc'=>'json-rpc','LoadBalancer'=>'load-balancer','RpcMultiplex'=>'rpc-multiplex'] as $ns=>$dir) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/$dir/src/");
}
$loader->addPsr4('Multiplex\\', getenv('M5_MULTIPLEX_SRC') . '/');
$ctx = new Context();
$fmt = new DataFormatter($ctx);
$path = new PathGenerator();
$pack = new JsonLengthPacker();
function check(bool $test, string $why): void {
    if (!$test) {
        throw new RuntimeException($why);
    }
}
function exact($sock, int $n): string {
    $all = '';
    while (strlen($all) < $n) {
        $part = fread($sock, $n-strlen($all));
        check(is_string($part) && $part !== '', 'short read');
        $all .= $part;
    }
    return $all;
}
function writeAll($sock, string $s): void {
    while ($s !== '') {
        $n = fwrite($sock, $s);
        check(is_int($n) && $n>0, 'write failed');
        $s = substr($s, $n);
    }
}
function listenLocal() {
    $listener = stream_socket_server('tcp://127.0.0.1:0');
    check((bool)$listener,'listen');
    echo 'LISTEN ',stream_socket_get_name($listener, false),PHP_EOL;
    fflush(STDOUT);
    return $listener;
}
if ($argv[1] === 'mux') {
    $mp = new Multiplex\Packer();
    $format = new Hyperf\RpcMultiplex\DataFormatter($ctx);
    $pack = new Hyperf\RpcMultiplex\Packer\JsonPacker();
    $s = stream_socket_accept(listenLocal(), 12);
    stream_set_timeout($s,5);
    $pending = [];
    for ($i=0;$i<3;$i++) {
        $len = exact($s,4);
        $size = unpack('N',$len)[1];
        check($size>=4 && $size<=2097152,'length');
        $p = $mp->unpack($len.exact($s,$size));
        if ($p->isHeartbeat()) {
            check($p->getBody()==='ping','heartbeat');
            writeAll($s,$mp->pack(new Multiplex\Packet(0,'pong')));
            continue;
        }
        $r = $pack->unpack($p->getBody());
        check($r['path']==='/order/find' && $r['extra']['version']===1,'mux path/extra');
        $ctx->setData($r['context']);
        $v = $r['data']['id'];
        $raw = $v==='404'
            ? $format->formatErrorResponse(new ErrorResponse($r['id'],404,'Missing',['reason'=>'absent']))
            : $format->formatResponse(new Response($r['id'],['id'=>$v]));
        $pending[] = $mp->pack(new Multiplex\Packet($p->getId(),$pack->pack($raw)));
    }
    check(count($pending)===2,'packet count');
    foreach (array_reverse($pending) as $frame) {
        writeAll($s,$frame);
    }
    fclose($s);
    exit;
}
if ($argv[1] === 'server') {
    // Minimal HTTP transport for Hyperf's actual formatter. The socket is
    // private to the test and accepts only bounded loopback requests.
    $listener = listenLocal();
    for ($i=0;$i<(int)$argv[2];$i++) {
        $sock = stream_socket_accept($listener,15);
        check((bool)$sock,'accept');
        stream_set_timeout($sock,4);
        check(str_starts_with(fgets($sock),'POST /rpc '),'HTTP path');
        $headers=[];
        while (($line=fgets($sock,8192))!==false && $line!=="\r\n") {
            [$name,$value]=explode(':',$line,2);
            $headers[strtolower($name)]=trim($value);
        }
        $n=(int)$headers['content-length'];
        check($n>0 && $n<=1048576,'limit');
        $message=json_decode(exact($sock,$n),true,flags:JSON_THROW_ON_ERROR);
        $md=$message['context'];
        check($message['id']===$md['request_id'] && $headers['x-request-id']===$message['id'],'request id');
        check($headers['traceparent']===$md['traceparent'],'trace context');
        $ctx->setData($md);
        $method=$message['method'];
        if ($method===$path->generate('PricingService','quote')) {
            $value=$message['params'];
            $value['caller']=$md['traceparent'];
            $value['deadline_ms']=$md['deadline_ms'];
            $value['request_id']=$md['request_id'];
            $value['engine']='php';
            $ret=$fmt->formatResponse(new Response($message['id'],$value));
        } elseif ($method==='/order/find' && $message['params']['id']==='404') {
            $ret=$fmt->formatErrorResponse(new ErrorResponse($message['id'],404,'Order not found',['reason'=>'absent']));
        } elseif ($method==='/order/find') {
            $ret=$fmt->formatResponse(new Response($message['id'],['id'=>$message['params']['id'],'engine'=>'php']));
        } else {
            $ret=$fmt->formatErrorResponse(new ErrorResponse($message['id'],-32601,'Method not found',null));
        }
        $json=json_encode($ret,JSON_THROW_ON_ERROR);
        writeAll($sock,"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: ".strlen($json)."\r\nConnection: close\r\n\r\n".$json);
        fclose($sock);
        $ctx->clear();
    }
    exit;
}
check($argv[1]==='client','mode');
[$http,$tcp,$id] = array_slice($argv,2);
check(preg_match('/^127\.0\.0\.1:[0-9]+$/D',$http)===1 && preg_match('/^127\.0\.0\.1:[0-9]+$/D',$tcp)===1,'host');
$md=['request_id'=>'php-m5','traceparent'=>'00-1234567890abcdef1234567890abcdef-0123456789abcdef-01','deadline_ms'=>(int)(microtime(true)*1000)+10000];
$ctx->setData($md);
$send=function(string $method,array $params,int|string $key)use($http,$path,$fmt): array {
    $req = $fmt->formatRequest(new Request($path->generate('OrderService',$method),$params,$key));
    $body = json_encode($req,JSON_THROW_ON_ERROR);
    $cfg=stream_context_create(['http'=>['method'=>'POST','timeout'=>4,'header'=>"Content-Type: application/json\r\nConnection: close",'content'=>$body]]);
    $res=json_decode(file_get_contents("http://$http/rpc",false,$cfg),true,flags:JSON_THROW_ON_ERROR);
    check($res['id']===$key,'changed id type');
    return $res;
};
$found=$send('find',[$id],9007199254740993);
check($found['result']['id']===$id && $found['result']['amount']==='1234567890123456.7890','precision');
$quote=$send('quote',['id'=>$id],'php-m5');
check($quote['result']['engine']==='php' && $quote['result']['id']===$id && $quote['result']['request_id']==='php-m5','nested request');
check($quote['result']['deadline_ms']<=$quote['context']['deadline_ms'] && $quote['context']['deadline_ms']<$md['deadline_ms'],'deadline');
$bad=$send('find',['id'=>'404'],'absent');
check($bad['error']['code']===404 && $bad['error']['data']['reason']==='absent','business error');
check($send('find',['id'=>42],'invalid')['error']['code']===-32602,'invalid params');
check($send('missing',[],'none')['error']['code']===-32601,'missing method');
$ctx->set('deadline_ms',1);
check($send('find',[$id],'expired')['error']['code']===-32001,'expired');
$ctx->setData($md);
$container=new Container(new DefinitionSource([]));
$container->set(SocketFactoryInterface::class,new SocketFactory());
ApplicationContext::setContainer($container);
$passed=false;
Swoole\Coroutine\run(function() use ($path,$pack,$ctx,$md,$tcp,$id,&$passed) {
    $ctx->setData($md);
    $formatter=new DataFormatter($ctx);
    $transport=new JsonRpcTransporter(['settings'=>['open_length_check'=>true,'package_length_type'=>'N','package_length_offset'=>0,'package_body_offset'=>4]]);
    $transport->setNodes([new Node('127.0.0.1',(int)explode(':',$tcp)[1])]);
    foreach (['one','two'] as $key) {
        $request=$formatter->formatRequest(new Request($path->generate('OrderService','find'),['id'=>$id],$key));
        $result=$pack->unpack($transport->send($pack->pack($request)));
        check($result['id']===$key && $result['result']['id']===$id,'TCP reply');
    }
    $passed=true;
});
check($passed,'coroutine did not finish');
echo json_encode(['php'=>PHP_VERSION,'swoole'=>SWOOLE_VERSION,'chain'=>$quote,'parent'=>$md['traceparent'],'tcp'=>2],JSON_THROW_ON_ERROR),PHP_EOL;
