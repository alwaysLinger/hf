<?php
declare(strict_types=1);

use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;
use Hyperf\Event\Stoppable;
use Psr\EventDispatcher\StoppableEventInterface;

require $argv[1];

final class Change implements StoppableEventInterface
{
    use Stoppable;

    public array $trace = [];
    public string $value = '';
}

final class Other {}

function record(string $id): Closure
{
    return static function (Change $e) use ($id): void {
        $e->trace[] = $id;
    };
}

function dispatch(array $listeners, bool $stopped = false): Change
{
    $p = new ListenerProvider();
    $p->on(Other::class, record('other'));
    foreach ($listeners as $listener) {
        $p->on(Change::class, ...$listener);
    }
    $e = (new Change())->setPropagation($stopped);
    return (new EventDispatcher($p))->dispatch($e);
}

$results = [];
$add = static function (string $case, mixed $value) use (&$results): void {
    $results[] = compact('case', 'value');
};
$a = record('A');
$b = record('B');
$c = record('C');
$add('event_empty', dispatch([])->trace);
$add('event_priority', dispatch([[$a, -1], [$b, 10], [$c, 10], [record('D'), 0]])->trace);
$add('event_equal_order', dispatch([[$a], [$b], [$c]])->trace);
$add('event_duplicate', dispatch([[$a], [$a], [$b]])->trace);
$add('event_pre_stopped', dispatch([[$a], [$b]], true)->trace);

$setStop = static function (bool $stop): Closure {
    return static function (Change $e) use ($stop): void {
        $e->trace[] = 'set';
        $e->setPropagation($stop);
    };
};
$add('event_stop', dispatch([[$a], [$setStop(true)], [$b]])->trace);
$add('event_resume', dispatch([[$setStop(false)], [$b]], true)->trace);

$write = static function (Change $e): void { $e->value = 'changed'; };
$read = static function (Change $e): void { $e->trace[] = $e->value; };
$changed = dispatch([[$write], [$read]]);
$add('event_mutation', [$changed->trace, $changed->value]);

$failure = new RuntimeException('failed');
$p = new ListenerProvider();
$p->on(Change::class, $a);
$p->on(Change::class, static function (Change $e) use ($failure): void {
    $e->trace[] = 'throw';
    throw $failure;
});
$p->on(Change::class, $b);
$e = new Change();
$caught = null;
try {
    (new EventDispatcher($p))->dispatch($e);
} catch (RuntimeException $err) {
    $caught = $err;
}
$add('event_error', [$e->trace, $caught === $failure]);

foreach (['event_cached' => [$a], 'event_cached_empty' => []] as $case => $initial) {
    $p = new ListenerProvider();
    foreach ($initial as $listener) {
        $p->on(Change::class, $listener);
    }
    $d = new EventDispatcher($p);
    $before = $d->dispatch(new Change())->trace;
    $p->on(Change::class, $b, 10);
    $add($case, [$before, $d->dispatch(new Change())->trace]);
}
echo json_encode($results, JSON_THROW_ON_ERROR), "\n";
