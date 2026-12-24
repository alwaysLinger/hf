# M7 · 运行时配置与组件生命周期

[配置实现](../../src/config/runtime.go) · [应用入口](../../src/kernel/app.go) · [生命周期](../../src/kernel/lifecycle.go) · [Go 1.26.12 记录](../../plans/m7/runtime-go126.txt) · [Go 1.27.0 记录](../../plans/m7/runtime-go127.txt)

## 设置运行参数

`hf generate` 生成的 `wired.Build()` 继续调用 `kernel.Build`。每个应用复用自己的配置仓库、事件总线和依赖容器。可在一个 `ConfigProvider` 中声明默认值，也可仅设置环境变量。

| 配置路径 | 环境变量 | 默认值 | 类型与限制 |
| --- | --- | --- | --- |
| `http.addr` | `HF_HTTP_ADDR` | `127.0.0.1:19503` | 主机和十进制端口，允许 IPv6 方括号，端口 0 请求系统分配，空主机表示监听所有接口 |
| `http.max_json_bytes` | `HF_HTTP_MAX_JSON_BYTES` | `1048576` | 正整数，环境变量为十进制文本。限制框架预读的 JSON 请求体 |
| `shutdown.grace` | `HF_SHUTDOWN_GRACE` | `3s` | 正的 `time.Duration` 或 Go 时长字符串，环境变量须含单位 |

~~~go
func ConfigProvider() map[string]any {
    return map[string]any{
        "http": map[string]any{
            "addr": "127.0.0.1:9501",
            "max_json_bytes": 2 << 20,
        },
        "shutdown": map[string]any{"grace": "5s"},
    }
}
~~~

优先级从高到低为本次 `serve HOST:PORT` 的显式地址、环境变量、应用配置、框架默认值。命令行地址仅影响本次监听。环境变量在构建时读取一次，空字符串也会触发校验。使用嵌套配置，避免把 `http.addr` 当作字面键。多个提供者重复声明同一标量会按原有合并规则生成列表，运行时拒绝把列表当单值使用。

内核在构造服务前校验并写入规范化配置，Boot 结束后按原环境快照再次校验。服务构造函数可注入 `*config.Repository`。构建完成后调用 `app.Runtime()` 获取类型化值。后续修改配置仓库不会重建现有监听器或影响已编译的 JSON 限制。每次构建使用新仓库。`config.LoadRuntime(repo, nil)` 适合离线校验，它忽略进程环境并保持仓库原样。

## 注册组件

在业务模块中通过生成装配的 Boot 函数或构造函数注入 `*kernel.Lifecycle`。手工装配时使用同一个 `app.Lifecycle`。下例假设 `Worker` 已在 DI 中注册，并实现了 `Start(context.Context) error` 和 `Stop(context.Context) error`。

~~~go
//hyperf:boot 100
func RegisterWorker(lc *kernel.Lifecycle, worker *Worker) error {
    return lc.Append(kernel.Hook{
        Name: "orders.worker",
        Start: worker.Start,
        Stop: worker.Stop,
    })
}
~~~

- 名称在每个应用内唯一，至少提供一个回调。注册顺序决定启动顺序。全部路由通过校验后冻结注册表并依次执行 Start。晚到的注册会返回错误。
- 启动回调同步执行，应在服务就绪后返回。启动上下文只用于启动操作。长期工作需有独立的取消与等待机制，Stop 应在返回前结束后台任务。每个进程都会构建自己的应用，命令行任务也会执行启动钩子，持续任务应按角色显式启用。
- Start 返回错误或发生 panic 时，内核先尝试清理当前部分启动的组件，然后按逆序停止已启动的组件，再释放 DI 资源。后续尚未进入启动阶段的组件不会执行 Stop。构造时已获取的连接或文件应交给构造函数的释放回调，避免依赖启动钩子回收或重复关闭。
- Start 的错误与所有清理错误通过 `errors.Join` 保留。Start 的 panic 在回滚后重新抛出。Stop 的 panic 转为错误，继续执行后续清理。Stop 要容忍启动仅完成一部分，避免递归调用 `app.Close()`。

## 运行与停止

`kernel.Run` 处理 Ctrl+C 和 SIGTERM。测试或嵌入现有进程时可用 `kernel.RunContext(ctx, app, args, writer)`，由调用者取消上下文。两者均接管并关闭应用。单独调用 `app.Call` 不会自动关闭，调用方应等待在途工作结束再执行 `app.Close()`。手工装配可用 `kernel.BuildContext` 设置启动上下文，成功后由运行入口单独管理生命周期。

[HTTP 排空](../components/application/README.md) 和 Stop 钩子各有一个独立的 `shutdown.grace` 时间窗口。HTTP 先停止接入，处理升级连接并等待请求退出。随后 Stop 钩子逆序共享新的截止时间，即使超时也会继续调用剩余钩子，最后由容器按获取顺序的逆序关闭资源。上下文需要回调主动响应，不能强制终止阻塞代码。并发或重复关闭只执行一次，并返回同一个结果。

## 复测

~~~bash
GOWORK=off go test -race -count=1 -v ./src/config ./src/kernel -run '^TestRuntime'
~~~

两个版本分别通过 9 项专项用例。回环 HTTP 服务对 2 字节的 `{}` 返回 200，对 3 字节的 `[1]` 返回 413。失败回滚次序为获取依赖、Boot、启动一、启动二、停止二、停止一、释放依赖。32 次并发关闭只触发一次 Stop，并保留同一截止错误。
