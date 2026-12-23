<?php
declare(strict_types=1);

use Hyperf\Session\Handler\RedisHandler;
use Hyperf\Session\Session;
use Swoole\Coroutine;
use Swoole\Coroutine\Channel;

$home = getenv('HYPERF_PHP_HOME');
$loader = require $home . '/root/vendor/autoload.php';
$loader->addPsr4('Hyperf\\Session\\', $home . '/hyperf/src/session/src/');
$namespace = getenv('M3_SESSION_RUN');
if (!preg_match('/\A[a-f0-9]{24}\z/', $namespace)) {
    throw new LogicException('run with the Go harness');
}
$redis = new Redis();
$redis->connect('127.0.0.1', (int) (getenv('M3_REDIS_PORT') ?: 16379), 3.0);
$redis->setOption(Redis::OPT_PREFIX, "m3:sessioncheck:{$namespace}:");
function must(bool $ok, string $why): void
{
    if (!$ok) {
        throw new RuntimeException($why);
    }
}

// Only the exact bytes emitted by Session::save in this process may reach
// Session::readFromHandler. No imported or modified session is deserialized.
final class FixtureHandler extends RedisHandler
{
    private array $known = [];
    public function write(string $id, string $data): bool
    {
        $ok = parent::write($id, $data);
        must($ok, 'SETEX');
        $this->known[$id] = $data;
        return $ok;
    }
    public function read(string $id): string|false
    {
        $data = parent::read($id);
        must($data === ($this->known[$id] ?? ''), 'unexpected bytes in test key');
        return $data;
    }
}
function openFixture(FixtureHandler $handler, string $tag): Session
{
    $s = new Session('m3_fixture', $handler, str_repeat($tag, 40));
    must($s->start(), 'start');
    return $s;
}
function snapshot(Session $s): array
{
    $values = $s->all();
    unset($values['_flash']);
    ksort($values);
    return $values;
}

// Two independent coroutines read the same initial contents before either
// saves. The channel fixes write order so the result is repeatable.
function overlap(FixtureHandler $handler, string $tag, string $last): array
{
    $s = openFixture($handler, $tag);
    $s->set('base', 'seed');
    $s->save();
    $ready = new Channel(2);
    $done = new Channel(2);
    $gates = ['left' => new Channel(1), 'right' => new Channel(1)];
    foreach ($gates as $side => $gate) {
        Coroutine::create(static function () use ($handler, $tag, $ready, $done, $gate, $side) {
            $s = openFixture($handler, $tag);
            must(snapshot($s) === ['base' => 'seed'], 'start snapshots');
            $s->set($side, true);
            $ready->push(true);
            must($gate->pop(3) === true, 'writer gate');
            $s->save();
            $done->push($side);
        });
    }
    must($ready->pop(3) && $ready->pop(3), 'read barrier');
    $order = [$last === 'left' ? 'right' : 'left', $last];
    foreach ($order as $side) {
        $gates[$side]->push(true);
        must($done->pop(3) === $side, 'write barrier');
    }
    $final = snapshot(openFixture($handler, $tag));
    must($final === ['base' => 'seed', $last => true], 'last writer outcome');
    return ['save_order' => $order, 'final' => $final];
}

if (($argv[1] ?? '') === 'verify') {
    $back = json_decode($redis->get('go:reply'), true, 512, JSON_THROW_ON_ERROR);
    must($back['v'] === 1 && $back['uid'] === '9007199254740993' && $back['title'] === '深圳'
        && $back['count'] === 1 && $back['paid'] === false && array_key_exists('note', $back)
        && $back['note'] === null && !isset($back['notice']), 'Go JSON reply');
    echo json_encode($back, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE), PHP_EOL;
    exit;
}

Coroutine\run(static function () use ($redis, $home) {
    $handler = new FixtureHandler($redis, 30);
    $session = openFixture($handler, 'A');
    $session->put(['uid' => '9007199254740993', 'title' => '深圳', 'count' => 0, 'paid' => false, 'note' => null]);
    $session->flash('notice', 'ok');
    $session->now('once', 'current');
    $current = snapshot($session);
    $session->save();
    $key = $session->getId();
    $first = $redis->pttl($key);
    usleep(200000);
    $next = openFixture($handler, 'A');
    $read = $redis->pttl($key);
    $second = snapshot($next);
    must(!isset($second['once']) && $second['notice'] === 'ok', 'flash next request');
    // Explicit, synthetic fields on a separate key, never native session bytes.
    $projection = ['v' => 1] + array_intersect_key($second, array_flip(['uid','title','count','paid','note','notice']));
    must($redis->setex('php:json', 30, json_encode($projection, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE)), 'projection');
    $next->save();
    $renew = $redis->pttl($key);
    $third = snapshot(openFixture($handler, 'A'));
    must(!isset($third['notice']) && $third['uid'] === '9007199254740993', 'aged flash');
    must($first > $read && $renew > $read && $renew <= 30000, 'TTL refresh');
    $overlap = [overlap($handler, 'B', 'right'), overlap($handler, 'C', 'left')];
    $quick = openFixture(new FixtureHandler($redis, 1), 'D');
    $quick->set('temporary', true);
    $quick->save();
    $source = [];
    foreach (['Session.php', 'FlashTrait.php', 'Handler/RedisHandler.php'] as $file) {
        $source[$file] = hash_file('sha256', $home . '/hyperf/src/session/src/' . $file);
    }
    echo json_encode([
        'php' => PHP_VERSION, 'phpredis' => phpversion('redis'), 'redis' => $redis->info('server')['redis_version'], 'swoole' => SWOOLE_VERSION,
        'source_sha256' => $source, 'current' => $current, 'next' => $second, 'third' => $third,
        'pttl_ms' => ['after_save' => $first, 'after_read' => $read, 'after_resave' => $renew],
        'overlap' => $overlap,
    ], JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE), PHP_EOL;
});
