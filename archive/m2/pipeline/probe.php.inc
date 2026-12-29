<?php
declare(strict_types=1);

use Hyperf\Pipeline\Pipeline;
use Psr\Container\ContainerInterface;

require $argv[1];
$container = new class implements ContainerInterface {
    public function get(string $id): mixed { throw new LogicException('unexpected class resolution'); }
    public function has(string $id): bool { return false; }
};

$out = [];
foreach (['identity','destination','nested','short','twice','pipe_error','destination_error',
          'catch','finally_error','finally_replaces_error','replace_pipes','replace_finally',
          'reuse','zero','post_error','retry'] as $case) {
    $steps = [];
    $log = static function (string $label) use (&$steps): void { $steps[] = $label; };
    $layer = static fn (string $name) => static function (int $v, Closure $next) use ($log, $name): int {
        $log("$name.in/$v");
        $result = $next($v + 1);
        $log("$name.out/$result");
        return $result + 10;
    };
    $outer = $layer('a');
    $inner = $layer('b');
    $stop = static function (int $v, Closure $next) use ($log): int {
        $log("stop/$v");
        return 0;
    };
    $special = static function (int $v, Closure $next) use ($case, $log): int {
        $log("special/$v");
        if ($case === 'pipe_error') {
            throw new DomainException('pipe');
        }
        if ($case === 'twice') {
            $first = $next($v);
            return $first + $next($v + 2);
        }
        if ($case === 'post_error') {
            $next($v);
            throw new DomainException('after');
        }
        try {
            return $next($v);
        } catch (DomainException $e) {
            $log('caught/' . $e->getMessage());
            return $case === 'retry' ? $next($v + 1) : 99;
        }
    };
    $dest = static function (int $v) use ($case, $log): int {
        $log("dest/$v");
        if (in_array($case, ['destination_error','catch','finally_replaces_error'], true)
            || ($case === 'retry' && $v === 4)) {
            throw new DomainException('dest');
        }
        return $v * 2;
    };
    $p = (new Pipeline($container))->send($case === 'zero' ? 0 : 2);
    if ($case === 'replace_finally') {
        $p->finally(static fn (int $v) => $log('old'));
    }
    $p->finally(static function (int $v) use ($case, $log): void {
        $log("finally/$v");
        if (in_array($case, ['finally_error','finally_replaces_error'], true)) {
            throw new DomainException('finally');
        }
    });
    match ($case) {
        'identity', 'destination', 'zero' => $p->through([]),
        'short' => $p->through($outer, $stop, $inner),
        'twice', 'pipe_error', 'catch', 'post_error', 'retry' => $p->through([$outer, $special, $inner]),
        'replace_pipes' => $p->through([$stop])->through([$inner]),
        default => $p->through($outer, $inner),
    };
    $results = [];
    $error = '';
    try {
        $results[] = in_array($case, ['identity','zero','reuse'], true) ? $p->thenReturn() : $p->then($dest);
        if ($case === 'reuse') {
            $results[] = $p->send(5)->thenReturn();
        }
    } catch (DomainException $e) {
        $error = $e->getMessage();
    }
    $out[] = ['case'=>'pipeline_' . $case, 'value'=>['results'=>$results, 'error'=>$error, 'steps'=>$steps]];
}
echo json_encode($out, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
