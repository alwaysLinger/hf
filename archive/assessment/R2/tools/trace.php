<?php
declare(strict_types=1);
// Run after php/setup.sh, from the experiment root:
// taskset -c 6 "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off tools/trace.php
use Hyperf\Context\Context;
use Hyperf\Coroutine\Coroutine;
use Swoole\Coroutine\Channel;

require (getenv('HYPERF_PHP_HOME') ?: '/tmp/hfphp-app') . '/root/vendor/autoload.php';

function snapshot(): array
{
    return ['tenant' => Context::get('tenant'), 'trace_id' => Context::get('trace_id'),
        'private' => Context::get('private')];
}

function receive(Channel $ch): mixed
{
    $value = $ch->pop(2.0);
    if ($value === false) {
        throw new RuntimeException('Coroutine barrier timed out');
    }
    return $value;
}

const ROUNDS = 100;
$checks = [];
$errors = [];
$sample = [];
function verify(string $key, mixed $observed, mixed $expected, int $round): void
{
    global $checks, $errors;
    $checks[$key] ??= ['passed' => 0, 'total' => 0];
    $checks[$key]['total']++;
    if ($observed === $expected) {
        $checks[$key]['passed']++;
    } else {
        $errors[] = compact('key', 'observed', 'expected', 'round');
    }
}

Hyperf\Coroutine\run(function () use (&$sample) {
    $empty = ['tenant' => null, 'trace_id' => null, 'private' => null];
    for ($r = 1; $r <= ROUNDS; ++$r) {
        $ready = new Channel(2);
        $release = new Channel(2);
        $children = new Channel(2);
        $resume = new Channel(2);
        $done = new Channel(2);
        $expected = [];
        foreach (['t1', 't2'] as $tenant) {
            $values = ['tenant' => $tenant, 'trace_id' => sprintf('%032x', $r * 10 + count($expected) + 1),
                'private' => 'local-' . $tenant];
            $expected[$tenant] = $values;
            Coroutine::create(function () use ($values, $ready, $release, $children, $resume, $done) {
                $initial = snapshot();
                foreach ($values as $key => $value) {
                    Context::set($key, $value);
                }
                $ready->push(Coroutine::id());
                receive($release); // Both parents have written distinct contexts.
                $before = snapshot();
                $reply = new Channel(1);
                Coroutine::fork(function () use ($children, $resume, $reply) {
                    $copied = snapshot();
                    Context::set('tenant', 'child-' . $copied['tenant']);
                    Context::set('trace_id', 'child-' . $copied['trace_id']);
                    $children->push(Coroutine::id());
                    receive($resume); // Both children have overwritten their local values.
                    $reply->push(['fork' => $copied, 'child_after' => snapshot()]);
                }, ['tenant', 'trace_id']);
                $child = receive($reply);
                $done->push(['key' => $values['tenant'], 'initial' => $initial, 'parent_before' => $before]
                    + $child + ['parent_after' => snapshot()]);
            });
        }
        $parents = [receive($ready), receive($ready)];
        $release->push(true);
        $release->push(true);
        $ids = [...$parents, receive($children), receive($children)];
        verify('four_live_distinct_coroutines', count(array_unique($ids)) === 4
            && count(array_filter($ids, [Coroutine::class, 'exists'])) === 4, true, $r);
        $resume->push(true);
        $resume->push(true);
        $remaining = $expected;
        for ($i = 0; $i < 2; ++$i) {
            $row = receive($done);
            $tenant = $row['key'];
            unset($remaining[$tenant]);
            $v = $expected[$tenant];
            verify('initially_empty', $row['initial'], $empty, $r);
            verify('parents_after_barrier', $row['parent_before'], $v, $r);
            verify('fork_allowlist', $row['fork'], array_replace($v, ['private' => null]), $r);
            verify('isolated_child_writes', $row['child_after'], ['tenant' => 'child-' . $tenant,
                'trace_id' => 'child-' . $v['trace_id'], 'private' => null], $r);
            verify('parents_after_child_writes', $row['parent_after'], $v, $r);
            if ($r === 1) {
                $sample[$tenant] = $row;
            }
        }
        verify('both_tenants_returned', $remaining, [], $r);
        verify('root_unchanged', snapshot(), $empty, $r);
    }
});
ksort($sample);
$total = array_sum(array_column($checks, 'total'));
$passed = array_sum(array_column($checks, 'passed'));
echo json_encode(['php' => PHP_VERSION, 'swoole' => SWOOLE_VERSION, 'rounds' => ROUNDS,
    'checks' => $checks, 'total' => $total, 'passed' => $passed, 'errors' => $errors,
    'first_round' => $sample], JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR), "\n";
exit($total === 13 * ROUNDS && $total === $passed ? 0 : 1);
