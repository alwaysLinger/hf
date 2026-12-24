<?php
declare(strict_types=1);

use Hyperf\HttpMessage\Uri\Uri;
use Hyperf\SocketIOServer\Parser\Decoder;
use Hyperf\SocketIOServer\Parser\Encoder;
use Hyperf\SocketIOServer\Parser\Packet;
use Hyperf\WebSocketClient\Client;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\WebSocketClient\\', "$home/hyperf/src/websocket-client/src/");
$loader->addPsr4('Hyperf\\SocketIOServer\\', "$home/hyperf/src/socketio-server/src/");

function check(bool $ok, string $why): void
{
    if (!$ok) {
        throw new RuntimeException($why);
    }
}

Swoole\Coroutine\run(function () use ($argv) {
    $client = new Client(new Uri($argv[1] . '/socket.io/?EIO=3&transport=websocket'));
    $decode = new Decoder();
    $encode = new Encoder();
    $open = (string) $client->recv(4);
    check(str_starts_with($open, '0') && !empty(json_decode(substr($open, 1), true)['sid']), 'handshake');
    check((string) $client->recv(4) === '40', 'default namespace');
    check($client->push('40/orders,') && (string) $client->recv(4) === '40/orders,', 'connect');
    foreach (['join'=>'joined','paid'=>'sent','leave'=>'left'] as $name=>$expected) {
        $event = Packet::create(['type'=>Packet::EVENT,'nsp'=>'/orders','id'=>'17','data'=>[$name, 'r']]);
        check($client->push('4' . $encode->encode($event)), 'emit');
        if ($name === 'paid') {
            $msg = $decode->decode((string) $client->recv(4));
            check($msg->type === Packet::EVENT && $msg->nsp === '/orders' && $msg->data === ['receipt',42], 'broadcast');
        }
        $ack = $decode->decode((string) $client->recv(4));
        check($ack->type === Packet::ACK && $ack->nsp === '/orders' && $ack->id === '17' && $ack->data === [$expected], 'ACK');
    }
    $client->close();
    printf("INTEROP OK PHP %s Swoole %s Hyperf WebSocketClient + SocketIO Parser join, paid, leave\n", PHP_VERSION, SWOOLE_VERSION);
});
