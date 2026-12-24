# M17 · 调用上下文与资源释放

[调用 API](../../../src/invocation/invocation.go) · [跨入口测试](../../../src/invocation/invocation_test.go) · [可靠队列测试](../../../src/queue/reliable/invocation_test.go) · [依赖作用域](../../m15/docs/scope.md)

框架为每个 HTTP 请求、命令、有效 RPC 方法调用和任务执行尝试建立独立的调用上下文。即使同一进程同步嵌套调用，子调用也有自己的 `contextx` 数据和 `di.Scoped` 实例。返回上一层时，外层实例仍然有效。取消信号、截止时间和常规 Go 上下文值向下传播。

## 使用已有入口

在处理函数、监听器或构造器中直接读取 `invocation.Current(ctx)`。HTTP 处理器使用 `r.Context()`。元数据仅说明当前调用来自哪里，不提供权限判定。名称可能来自调用者，不适合作为无限制的指标标签。

| 入口 | `Info.Kind` | `Info.Name` | 资源释放时机 |
| --- | --- | --- | --- |
| [web.App.ServeHTTP](../../../src/web/web.go) | `invocation.HTTP` | HTTP 方法，如 `GET` | 结束事件执行完毕后。请求解析提前失败时同样释放 |
| [kernel.App.Call](../../../src/kernel/app.go) 以及已装配的 `app.Commands[name]` | `invocation.Command` | 命令名 | 该次命令返回或 panic 时 |
| [rpc.Server.Dispatch](../../../src/rpc/server.go) | `invocation.RPC` | 已注册的方法名 | 处理方法、编码结果及校验响应后，记录最终观测结果前 |
| [queue.Worker](../../../src/queue/worker.go) 和 [reliable.Queue](../../../src/queue/reliable/worker.go) | `invocation.Job` | 消息名称 | 每次处理尝试结束。重试、重新投递都会创建新实例 |

同一次 HTTP 请求的接收、处理、结束事件和路由共享同一作用域。经 `POST /rpc` 调用的 JSON-RPC 方法另有自己的作用域。RPC 保留对请求头与消息体元数据的冲突检查，未显式提供的关联字段可从有效的进程内追踪上下文继承。方法名不存在、协议报文不合法等情况不会执行方法。

在 worker 中，`contextx` 数据和依赖实例不会随任务消息跨进程传输。使用 `telemetry.Job` 和 `Recorder.JobHandler` 可传递请求 ID 与追踪关系。后台任务受消费进程及本次尝试的截止时间约束，生产者的截止时间不写入任务。底层消息驱动直接调用的自定义处理器若绕过上述 worker，需要自行建立作用域。

## 自定义调用边界

下面的函数可放入自定义任务适配器。调用方传入共享的 `*di.Scoped[T]` 工厂，每次调用创建或复用本次尝试中的实例。

~~~go
func process[T any](ctx context.Context, name string, service *di.Scoped[T], handle func(context.Context, T) error) error {
    _, err := invocation.Run(ctx, invocation.Job, name, func(child context.Context) (struct{}, error) {
        v, err := service.Get(child)
        if err != nil {
            return struct{}{}, err
        }
        return struct{}{}, handle(child, v)
    })
    return err
}
~~~

使用 `context`、`github.com/huangdijia/hyperf-go/src/di` 及 `github.com/huangdijia/hyperf-go/src/invocation`。已有框架边界内，直接传递当前上下文即可共享实例。再次调用 `Run` 或 `Begin` 会主动隔离数据。多个 goroutine 共用一个实例时，业务代码仍要保证实例并发安全，并在返回前等待所有使用者退出。

`invocation.Run` 返回处理结果和错误，业务错误与清理错误可用 `errors.Is` 分别判断。panic 时先清理再向上传播。需要按协议处理清理失败时，可用 `invocation.Begin` 获取上下文和作用域，调用方负责在所有使用者退出后执行 `scope.Close()`。关闭时先取消子上下文，等候构造完成，再按获取顺序的逆序释放资源。并发或重复关闭只执行一次。`Current` 在已结束的上下文上仍可能返回元数据，服务可用性需检查 `ctx.Err()` 与 `Get` 的返回值。

## 清理失败时的行为

- HTTP 响应可能已经发送。框架只记录固定告警，不改写响应，不输出清理错误原文。
- 命令返回合并后的错误。清理函数应自行避免在错误文本中包含机密。
- RPC 成功后若释放失败，框架清空结果并返回 `-32603`。已有业务错误码和超时保持原语义。panic 与清理错误不会将内部错误内容写入 RPC 报文。
- 普通队列根据处理器本身的错误决定重试与永久失败。处理失败时把释放错误附加到错误链。处理成功后仅记录释放失败告警，不因此重复执行已完成的副作用。可靠队列保持原来的状态转换与失败分类。多次交付仍可能发生，业务写入仍需幂等。

## 复测

在仓库根目录执行。用例覆盖 32 次并行调用、嵌套 HTTP → 命令 → RPC → 任务重试、追踪与截止时间、清理失败、panic 和取消。可靠队列专项单测直接验证业务处理入口，无需连接 Redis。

~~~bash
GOWORK=off go test -mod=readonly -race -count=1 -v ./src/invocation ./src/queue/reliable -run '^TestM17Invocation'
~~~
