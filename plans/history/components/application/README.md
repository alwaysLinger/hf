# HTTP 应用生命周期

使用 `kernel.App` 时，请先阅读[配置与生命周期](../../../m7/docs/runtime.md)，了解启动回滚、Hook 和容器释放顺序。

直接使用 HTTP 服务时，应用入口负责接收信号、创建监听器。调用 `application.Serve` 后，监听器和应用的关闭职责一并移交。以下代码假定 `example.New` 已构建出 `app` 与 `closeApp`。

~~~go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()
ln, err := net.Listen("tcp", "127.0.0.1:19502")
if err != nil {
    return errors.Join(err, closeApp())
}
return application.Serve(ctx, ln, app, closeApp, 3*time.Second)
~~~

- `grace` 必须大于零。已取消的上下文会跳过启动。参数校验失败和跳过启动时，仍会关闭传入的监听器并调用非空的 `closeApp`。调用方无需再次关闭。
- 取消上下文或监听器发生永久错误时，关闭请求入口并执行 `http.Server.Shutdown`。即使连接已建立，尚未获准进入的请求也不会调用业务处理函数，客户端可能看到断开或 503。
- 实现 `application.Drainer` 的顶层处理器会在停止接入后先收到 `Drain(ctx)`，与 HTTP 共用剩余宽限期。已升级的连接由处理器自行关闭。普通 mux 需显式转发，参见[长连接示例](../../../../src/modules/checkout/realtime.go)。
- 已进入的请求保留上层上下文的值。停机信号和上层截止时间只触发排空，客户端断开仍可取消请求。业务超时应在请求内部单独设置。HTTP 读请求头的超时为 5 秒。
- 宽限期耗尽时，强制断开连接并取消请求上下文。处理函数及其 `defer` 全部返回后，才调用一次 `closeApp`。若传入 `di.Container.Close`，它会按 `Own` 登记的逆序释放资源。用 `errors.Is` 可同时识别 `context.DeadlineExceeded`、监听错误和应用清理错误。

## 部署边界

`grace` 只约束 HTTP 优雅排空阶段。处理函数必须响应 `r.Context().Done()`，关闭回调也需要自行设置超时。若处理函数永不返回，`Serve` 会继续等待，避免释放仍在使用的依赖。应由进程管理器设置更长的最终退出期限，硬终止不会执行 Go 清理回调。

仅管理同步 HTTP 请求。处理函数启动的后台工作需要在返回前自行等待，或由应用另行管理并在关闭依赖前停止。劫持连接、WebSocket、独立任务及多进程重载不在此接口的生命周期保证内。这里验证 Go 宿主自己的停机约定，未与 Swoole 的进程信号语义作等价性比较。

## 验证

在模块根目录执行。进程测试需要支持 SIGTERM、SIGKILL 和 Go 竞态检测的 Unix 环境及 Python 3。输出目录必须尚不存在。

~~~bash
python3 application/verify.py /tmp/hyperf-go-application-run
~~~

脚本运行三轮 `go test -race`，再用 `go build -race` 编译独立测试宿主。每个子进程使用系统分配的回环端口。父进程在业务请求已进入后发送真实 SIGTERM，等监听器关闭后再次尝试连接，要求新连接被拒绝。通过标准输入控制在途请求何时返回。

| 场景 | 在途请求 | 资源释放 | Python 观察到的子进程返回码 |
| --- | --- | --- | --- |
| graceful | 获准继续，收到 200 和完整响应体 | B → A | 0 |
| timeout | 宽限期耗尽，连接断开，处理函数响应取消后返回 | B → A | 1 |
| stuck | 观察到取消后仍阻塞，父进程确认仍存活再发 SIGKILL | 未执行 | −9 |

`summary.json` 汇总结果。`go.log` 保存测试和编译日志。各场景的 `.stdout`、`.stderr` 保留子进程原始输出，`.jsonl` 记录父进程的信号、网络观测及子进程事件。两侧时间均以微秒表示，各自从本进程的场景起点计时。`cancel_ms` 是父进程从发送信号到观测取消的耗时，包含调度及管道延迟。
