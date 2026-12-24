# 同步事件派发

`event.New()` 创建分发器。先用 `On(name, priority, listener)` 注册，再调用 `Dispatch(ctx, name, payload)`。名称按字符串精确匹配。空名称、空监听器会返回错误。普通优先级传 `0`，数值越大越先执行。同级按注册顺序执行，重复注册会重复调用。

**应在首次派发前完成注册。** Hyperf 3.2.9 会缓存具名事件第一次派发时的队列，包括空队列。Go 也按名称保留这份快照。此后对同名事件调用 `On` 仍可成功，但新监听器不会生效。更新时请新建分发器并注册完整列表。使用固定事件名，避免把请求 ID 等无界数据放入缓存键。

每个监听器都收到原始 `ctx` 和 `payload`。共享可变结构体时传指针。监听器返回错误会立即结束派发并原样返回错误。成功执行后才检查 `Stoppable.IsPropagationStopped()`，所以预先停止的事件仍会执行第一个监听器。如果它清除停止标记，后续监听器继续执行。正常停止返回 `nil`。

分发器可并发使用，调用监听器前会释放锁。并发派发时，调用者负责保证监听器和共享数据安全。监听器自行处理上下文取消。需要匹配 PHP 的父类与接口时，可选用 [NewNamed 显式映射](../../../m3/polymorph/README.md)。匿名类缓存例外、容器发现、注解和日志尚未覆盖。Go 以 `error` 表达失败，不提供布尔返回值。

## 验证

从 Go 模块根目录运行。PHP 探针加载安装好的 Hyperf 运行时，两个探针输出相同结构的 JSON 数组。

~~~bash
go test -race ./event/...
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off event/probe.php "$HYPERF_PHP_HOME/root/vendor/autoload.php"
go run ./event/cmd/probe
~~~

## 上游依据

Hyperf v3.2.9 的 [事件机制](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/event.md) 对应 `docs/zh-cn/event.md`。派发、缓存、停止和同级排序分别见 [EventDispatcher.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/EventDispatcher.php)、[ListenerProvider.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/ListenerProvider.php)、[Stoppable.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/Stoppable.php) 和 [SplPriorityQueue.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/stdlib/src/SplPriorityQueue.php)。
