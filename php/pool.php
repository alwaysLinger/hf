<?php
declare(strict_types=1);

use Hyperf\Database\Model\Register;
use Swoole\Coroutine;
use Swoole\Coroutine\Channel;

/** Single connection, distinct request coroutines. No persistent test data. */
function borrow(Closure $check): array
{
    $next = new Channel(1);
    Coroutine::create(static function () use ($next, $check) {
        $result = null;
        // Swoole executes defers LIFO. Register this callback before borrowing
        // so that Hyperf releases the connection before the next loan.
        Coroutine::defer(static function () use ($next, &$result) {
            $next->push($result);
        });
        try {
            $db = Register::resolveConnection();
            $result = $check($db) + [
                'connection' => (string) $db->scalar('SELECT CONNECTION_ID()'),
                'level' => $db->transactionLevel(),
                'pdo_tx' => $db->getPdo()->inTransaction(),
                'session' => $db->scalar('SELECT @m3_tenant'),
            ];
        } catch (Throwable $e) {
            $result = $e;
        }
    });
    $result = $next->pop(6);
    if ($result instanceof Throwable) {
        throw $result;
    }
    if (!is_array($result)) {
        throw new RuntimeException('borrow timed out');
    }
    return $result;
}

function poolProbe(Observation $obs): array
{
    $first = borrow(static function ($db) {
        $db->statement("SET @m3_tenant = 'alice'");
        $db->beginTransaction();
        return []; // Deliberately omit commit or rollback.
    });
    $second = borrow(static fn ($db) => []);
    $cleanup = borrow(static function ($db) {
        $db->statement('SET @m3_tenant = NULL');
        return [];
    });
    $last = borrow(static fn ($db) => []);
    return [
        'first' => $first, 'second' => $second, 'cleanup' => $cleanup, 'last' => $last,
        'same_connection' => count(array_unique(array_column([$first, $second, $cleanup, $last], 'connection'))) === 1,
        'native_events' => $obs->events,
    ];
}
