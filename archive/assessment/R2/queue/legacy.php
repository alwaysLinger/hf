<?php
declare(strict_types=1);

// A private, local Redis process and locally generated test messages only.
// Load the exact original packages without adding Redis to the benchmark HTTP app.
use Hyperf\AsyncQueue\Driver\ChannelConfig;
use Hyperf\AsyncQueue\Driver\RedisDriver;
use Hyperf\AsyncQueue\Job;
use Hyperf\AsyncQueue\JobMessage;
use Hyperf\Codec\Packer\PhpSerializerPacker;
use Hyperf\Redis\RedisProxy;
$home = getenv('HYPERF_PHP_HOME') ?: '/tmp/hfphp-app';
$loader = require $home . '/root/vendor/autoload.php';
$loader->addPsr4('Hyperf\\AsyncQueue\\', $home . '/hyperf/src/async-queue/src');
$loader->addPsr4('Hyperf\\Redis\\', $home . '/hyperf/src/redis/src');
final class RedisForLab extends RedisProxy {
    public bool $stopAfterPop = false;
    public function __construct(private Redis $conn) {}
    public function __call(string $name, array $arguments): mixed {
        $v = $this->conn->$name(...$arguments);
        if ($this->stopAfterPop && strtolower($name) === 'brpop') {
            $this->stopAfterPop = false;
            throw new RuntimeException('injected interruption after BRPOP');
        }
        return $v;
    }
}
final class DriverForLab extends RedisDriver {
    // Inject an isolated Redis connection. Keep the original push, pop, ack and reload code.
    public function __construct(RedisForLab $redis) {
        $this->redis = $redis;
        $this->channel = new ChannelConfig('lab');
        $this->packer = new PhpSerializerPacker();
        $this->timeout = 1;
        $this->handleTimeout = 1;
        $this->retrySeconds = 1;
    }
}
final class Notice extends Job {
    public function __construct(public string $tenant, public string $id) {}
    public function handle() {}
}
function check(bool $ok, string $name): void {
    if (!$ok) throw new RuntimeException($name);
}
$r = new Redis();
check($r->connect('127.0.0.1', (int)$argv[1], 1), 'socket');
check($r->auth(getenv('TEMP_REDIS_PASS')), 'auth');
$proxy = new RedisForLab($r);
$d = new DriverForLab($proxy);
$j = new Notice('demo','A1');
$stats = ['server' => $r->info('server')['redis_version']];
$d->push($j); $d->push($j);
[$a,$m] = $d->pop();
[$b,$n] = $d->pop();
check($m instanceof JobMessage && $a === $b && $n->job()->id === 'A1', 'same payload');
$stats['reserved_for_two'] = $r->zCard('lab:reserved');
$stats['ack'] = [$d->ack($a),$d->ack($b)];
check($stats['reserved_for_two'] === 1 && $stats['ack'] === [true,false], 'reservation');
$stats['delayed_push'] = [$d->push($j,60),$d->push($j,60)];
$stats['delayed_count'] = $d->info()['delayed'];
check($stats['delayed_count'] === 1,'delayed');
$d->delete($j);
$d->push($j); $proxy->stopAfterPop = true;
try { $d->pop(); throw new RuntimeException('missing failure'); }
catch (RuntimeException $e) { check(str_starts_with($e->getMessage(),'injected'), 'injected exception'); }
$stats['interrupted'] = $d->info() + ['reserved'=>$r->zCard('lab:reserved')];
check(array_sum($stats['interrupted'])===0,'after BRPOP');
$d->push($j); [$a,$m]=$d->pop();
sleep(2);
$stats['before_poll'] = $r->zCard('lab:reserved');
$d->pop();
$stats['after_poll_timeout']=$d->info()['timeout'];
$stats['reloaded']=$d->reload('timeout');
[$b,$n]=$d->pop();
check($a===$b && $stats['before_poll']===1 && $stats['after_poll_timeout']===1 && $stats['reloaded']===1 && $d->ack($b),'timeout');
$stats['bytes']=strlen($a);
$stats['prefix']=substr($a,0,39);
// Convert only an already trusted in-memory fixture. No external PHP object input.
$stats['event']=['version'=>1,'tenant'=>$m->job()->tenant,'id'=>$m->job()->id,'attempts'=>$m->getAttempts()];
file_put_contents($argv[2].'/legacy.bin',$a);
file_put_contents($argv[2].'/event.json',json_encode($stats['event'],JSON_THROW_ON_ERROR));
echo json_encode($stats,JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES|JSON_THROW_ON_ERROR),PHP_EOL;
