<?php
declare(strict_types=1);

use Hyperf\Context\Context;
use Hyperf\Contract\ApplicationInterface;
use Hyperf\Coroutine\Coroutine;
use Hyperf\DbConnection\Db;
use Hyperf\Di\ClassLoader;
use Hyperf\HttpServer\MiddlewareManager;
use Hyperf\HttpServer\Router\DispatcherFactory;
use Probe\Rules;
use Swoole\Coroutine\Channel;

define('BASE_PATH', getcwd());
$loader = require BASE_PATH . '/vendor/autoload.php';
$loader->addPsr4('Probe\\', BASE_PATH . '/app');
define('SWOOLE_HOOK_FLAGS', Hyperf\Engine\DefaultOption::hookFlags());
ClassLoader::init();
$container = require BASE_PATH . '/config/container.php';
$container->get(ApplicationInterface::class);
$checks = [];
function expectValue(string $name, mixed $actual, mixed $expected): void
{
    global $checks;
    $checks[$name] = ['observed' => $actual, 'expected' => $expected, 'passed' => $actual === $expected];
}

$failed = null;
Hyperf\Coroutine\run(function () use ($container, &$failed) {
    try {
        $s = $container->get(Rules::class);
        expectValue('proxy_loaded', str_ends_with((new ReflectionClass($s))->getFileName(), '.proxy.php'), true);
        expectValue('di_get_shared', $container->get(Rules::class) === $s, true);
        expectValue('di_make_fresh', $container->make(Rules::class) !== $s, true);
        expectValue('property_and_constructor_same', $s->cache === $s->viaConstructor, true);
        expectValue('value_config', $s->driver, 'sqlite');
        $s->around();
        expectValue('aspect_order', $s->events, ['outer+', 'inner+', 'method', 'inner-', 'outer-']);
        $s->callInternal('ok', false);
        foreach (['callInternal', 'save'] as $method) {
            $expectedFailure = false;
            try {
                $s->{$method}($method, true);
            } catch (Throwable $e) {
                $expectedFailure = str_contains($e->getMessage(), 'CHECK constraint failed');
            }
            expectValue($method . '_check_failure', $expectedFailure, true);
        }
        expectValue('tx_levels_on_internal_success_internal_failure_direct_failure', $s->txLevels, [1,1,1]);
        $pdo = Db::connection()->getPdo();
        foreach (['leads','outbox'] as $table) {
            expectValue($table . '_ids_after_rollback', $pdo->query("SELECT id FROM $table ORDER BY id")->fetchAll(PDO::FETCH_COLUMN), ['ok']);
        }
        expectValue('tx_level_after_failures', Db::transactionLevel(), 0);
        expectValue('cache_calls', [$s->readA('q'), $s->readA('q'), $s->readB('q')], [1,1,2]);
        $cache = $s->cache->getDriver();
        expectValue('keys_before_eviction', [$cache->has('A:q'), $cache->has('B:q')], [true,true]);
        try {
            $s->removeThenThrow('q');
        } catch (RuntimeException $e) {
            if ($e->getMessage() !== 'intentional') {
                throw $e;
            }
        }
        expectValue('keys_at_method_entry', $s->eviction, [false,false]);
        expectValue('reads_after_failed_method', [$s->readA('q'),$s->readB('q')], [3,4]);
        expectValue('retry_second_attempt', $s->retryOnce(), 2);

        $container->get(DispatcherFactory::class)->getDispatcher('http');
        $get = MiddlewareManager::get('http','/sample','GET');
        expectValue('repeatable_middleware_declared', count($get), 3);
        expectValue('deduplicated_priority_order', array_values(MiddlewareManager::sortMiddlewares($get)), ['B','A']);
        expectValue('head_falls_back_to_get', MiddlewareManager::get('http','/sample','HEAD') === $get, true);
        Context::set('tenant', 't1');
        Context::set('other', 'sensitive');
        $ch = new Channel(2);
        Coroutine::create(function () use ($ch) {
            $ch->push([Context::get('tenant'), Context::get('other')]);
        });
        expectValue('create_context', $ch->pop(2), [null,null]);
        Coroutine::fork(function () use ($ch) {
            $v = [Context::get('tenant'), Context::get('other')];
            Context::set('tenant', 't2');
            $ch->push($v);
        }, ['tenant']);
        expectValue('fork_allowlist', $ch->pop(2), ['t1',null]);
        expectValue('parent_tenant', Context::get('tenant'), 't1');
    } catch (Throwable $e) {
        $failed = $e;
    } finally {
        Hyperf\Coordinator\CoordinatorManager::until(Hyperf\Coordinator\Constants::WORKER_EXIT)->resume();
    }
});
if ($failed) {
    fwrite(STDERR, (string) $failed);
}
$passed = count(array_filter($checks, fn($c) => $c['passed']));
echo json_encode(['php'=>PHP_VERSION,'swoole'=>SWOOLE_VERSION,'sqlite'=>SQLite3::version()['versionString'],
    'checks'=>$checks,'total'=>count($checks),'passed'=>$passed], JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR), "\n";
exit(!$failed && $passed === count($checks) && $passed >= 23 ? 0 : 1);
