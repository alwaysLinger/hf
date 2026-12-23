<?php

declare(strict_types=1);

use Composer\InstalledVersions;
use Hyperf\Context\Context;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Hyperf\Event\Stoppable;
use Psr\EventDispatcher\StoppableEventInterface;

require $argv[1] ?? __DIR__ . '/vendor/autoload.php';

interface Marker {}
class Change implements Marker, StoppableEventInterface
{
    use Stoppable;
    public string $value = '';
}
final class ChildChange extends Change {}

function dispatcher(array $registrations): EventDispatcher
{
    $provider = new ListenerProvider();
    foreach ($registrations as $registration) {
        $provider->on(...$registration);
    }
    return new EventDispatcher($provider);
}

function probeTx(string $mode): array
{
    $conn = new PDO('sqlite::memory:');
    $conn->exec('CREATE TABLE entries (id INTEGER)');
    $trace = [];
    $failure = new RuntimeException('probe-listener-failure');
    $d = dispatcher([[Change::class, static function (Change $e) use (&$trace, $conn, $mode, $failure) {
        $trace[] = sprintf('ordinary:tx=%s:%s', $conn->inTransaction() ? 'true' : 'false', Context::get('trace'));
        if ($mode === 'fail_now') {
            throw $failure;
        }
    }]]);
    $conn->beginTransaction();
    $conn->exec('INSERT INTO entries VALUES (1)');
    $caught = false;
    try {
        $d->dispatch(new Change());
        $trace[] = 'dispatch_return';
        if ($mode === 'rollback') {
            $conn->rollBack();
        } else {
            $conn->commit();
        }
    } catch (RuntimeException $e) {
        if ($e !== $failure) {
            throw $e;
        }
        $trace[] = 'dispatch_throw';
        $caught = true;
        $conn->rollBack();
    }
    $trace[] = 'tx_return';
    $rows = (int) $conn->query('SELECT COUNT(*) FROM entries')->fetchColumn();
    return compact('trace', 'rows', 'caught');
}

function probe(): array
{
    $out['runtime'] = [
        'php' => PHP_VERSION,
        'swoole' => phpversion('swoole'),
        'version' => InstalledVersions::getPrettyVersion('hyperf/event'),
        'context' => InstalledVersions::getPrettyVersion('hyperf/context'),
        'engine' => InstalledVersions::getPrettyVersion('hyperf/engine'),
        'sqlite' => (new PDO('sqlite::memory:'))->query('SELECT sqlite_version()')->fetchColumn(),
        'dispatcher_sha256' => hash_file('sha256', (new ReflectionClass(EventDispatcher::class))->getFileName()),
        'provider_sha256' => hash_file('sha256', (new ReflectionClass(ListenerProvider::class))->getFileName()),
    ];
    $trace = [];
    $log = static function (string $name) use (&$trace) { $trace[] = $name; };
    $take = static function () use (&$trace) { $result = $trace; $trace = []; return $result; };
    $a = [Change::class, static fn (Change $e) => $log('A')];
    $b = [Change::class, static fn (Change $e) => $log('B')];
    $i = [Marker::class, static fn (Marker $e) => $log('I')];
    $cases = [
        'empty' => [],
        'equal_order' => [$a, $i, $b],
        'duplicate' => [$a, $a, $b],
        'interface_last' => [$a, $b, $i],
        'priority' => [[...$a, -1], [...$i, 10], [...$b, 10]],
        'stop' => [[Change::class, static function (Change $e) use ($log) { $log('A'); $e->setPropagation(true); }], $b],
        'return_false' => [[Change::class, static function (Change $e) use ($log) { $log('A'); return false; }], $b],
    ];
    foreach ($cases as $name => $registrations) {
        dispatcher($registrations)->dispatch(new Change());
        $out[$name] = $take();
    }
    dispatcher([$a, $b])->dispatch((new Change())->setPropagation(true));
    $out['pre_stopped'] = $take();
    $event = new Change();
    $returned = dispatcher([
        [Change::class, static function (Change $e) use ($log) { $log('A'); $e->value = 'changed'; }],
        [Change::class, static fn (Change $e) => $log($e->value)],
    ])->dispatch($event);
    $out['mutation'] = ['trace' => $take(), 'value' => $event->value, 'same_object' => $event === $returned];
    $failure = new RuntimeException('listener-A');
    $matched = false;
    try {
        dispatcher([
            [Change::class, static function (Change $e) use ($log, $failure) { $log('A'); throw $failure; }],
            $b,
        ])->dispatch(new Change());
    } catch (RuntimeException $e) {
        $matched = $e === $failure;
    }
    $out['fail_fast'] = ['trace' => $take(), 'matched' => $matched];
    $provider = new ListenerProvider();
    $provider->on(...$a);
    $old = new EventDispatcher($provider);
    $old->dispatch(new Change());
    $before = $take();
    $provider->on(...$b);
    $old->dispatch(new Change());
    $after = $take();
    $old->dispatch(new ChildChange());
    $child = $take();
    dispatcher([$a, $b])->dispatch(new Change());
    $out['registry'] = ['initial' => $before, 'same_class' => $after, 'new_subclass' => $child, 'rebuilt' => $take()];
    Context::set('trace', 'request-17');
    $cid = Swoole\Coroutine::getCid();
    dispatcher([[Change::class, static function (Change $e) use ($log, $cid) {
        $log(Context::get('trace'));
        $log($cid > 0 && $cid === Swoole\Coroutine::getCid() ? 'same_coroutine' : 'other');
    }]])->dispatch(new Change());
    $out['context'] = $take();
    foreach (['commit', 'rollback', 'fail_now'] as $mode) {
        $out['tx_' . $mode] = probeTx($mode);
    }
    Context::destroy('trace');
    return $out;
}

Swoole\Coroutine\run(static function () {
    echo json_encode(probe(), JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR), "\n";
});
