<?php

declare(strict_types=1);

use Hyperf\Context\Context;
use Hyperf\Engine\Coroutine;
use Swoole\Coroutine\Channel;

require $argv[1];

$rows = [];
$record = static function (string $case, mixed $value) use (&$rows): void {
    $rows[] = ['case' => $case, 'value' => $value];
};

Swoole\Coroutine\run(static function () use ($record): void {
    $id = Coroutine::id();
    if ($id <= 0) {
        throw new RuntimeException('Expected a live Swoole coroutine');
    }

    $record('missing_default', Context::get('probe', 'fallback'));
    $record('missing_has', Context::has('probe'));
    Context::set('probe', 'first');
    $record('set_get', Context::get('probe'));
    Context::set('probe', 'second');
    $record('overwrite', Context::get('probe'));
    foreach (['zero' => 0, 'false' => false, 'empty_string' => '', 'null' => null] as $name => $value) {
        Context::set('probe', $value);
        $record($name . '_has', Context::has('probe'));
        $record($name . '_get', Context::get('probe', 'fallback'));
    }
    Context::set('probe', 'present');
    Context::destroy('probe');
    $record('destroy_has', Context::has('probe'));
    Context::destroy('probe');
    $record('destroy_again', Context::get('probe'));

    Context::set('trace', 'parent');
    Context::set('counter', 10);
    Context::set('nullable', null);
    $done = new Channel(1);
    Coroutine::create(static function () use ($record, $id, $done): void {
        if (Coroutine::id() <= 0 || Coroutine::id() === $id) {
            throw new RuntimeException('Expected a separate child coroutine');
        }
        $record('child_fresh', Context::has('trace'));
        Context::set('trace', 'child');
        $record('child_write', Context::get('trace'));
        Context::set('local', 'discard');
        Context::copy($id, ['trace', 'unknown', 'trace']);
        $record('copy_selected', Context::get('trace'));
        $record('copy_excludes', Context::has('counter'));
        $record('copy_missing', Context::has('unknown'));
        $record('copy_replaces', Context::has('local'));
        Context::set('local', 'discard');
        Context::set('nullable', 'discard');
        Context::copy($id);
        $record('copy_all', Context::get('counter'));
        $record('copy_all_null', Context::get('nullable', 'fallback'));
        $record('copy_all_replaces', Context::has('local'));
        Context::set('trace', 'updated');
        Context::destroy('counter');
        $record('child_after_copy', Context::get('trace'));
        Context::copy($id, ['unknown']);
        $record('copy_no_match', Context::has('trace'));
        $done->push(true);
    });
    if ($done->pop(5) !== true) {
        throw new RuntimeException('Child did not finish');
    }
    $record('parent_after_write', Context::get('trace'));
    $record('parent_after_destroy', Context::get('counter'));
    Context::copy($id, ['counter']);
    $record('self_copy_kept', Context::get('counter'));
    $record('self_copy_removed', Context::has('trace'));
});

echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
