# 规划启动回滚与优雅停机

依赖初始化一半失败如何回收？单次调用资源选 [hf-context](hf-context.md)。

Roll back failed HF startup hooks and drain running work.

## 实施步骤

1. 在构造函数或 `//hyperf:boot` 中向 `*kernel.Lifecycle` 追加具名 `kernel.Hook`，返回 Append 错误。Start 可取消，Stop 必须兼容半初始化，工厂与钩子只设一个释放者。
2. 新入口在装配前监听 SIGTERM，把同一可取消上下文传给 `wired.BuildContext` 和 `kernel.RunContext`。旧 `main.go` 对照新骨架手动迁移。启动取消后 10 秒仍未完成回滚或收到第二次信号会强制退出，清理可能中断。用 `app.BeginDrain()` 单向摘流，已注册的存活探针保留，`app.HTTP` 拒绝新请求并允许在途请求完成。单独启动的 RPC 监听器需另行管理。自托管由宿主摘流、停止监听和关闭应用。按摘流延迟、在途请求、清理耗时留出终止预算。同步回调仅调用 `app.RequestShutdown()`，外层再等待。`app.Shutdown(ctx)` 超时不代表清理停止。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/kernel.Hook`，明确 Start 与 Stop 的上下文和错误返回方式。

## 场景一 · 初始化中途失败

- 前置 依次登记连接、索引、任务三个钩子并记录阶段。
- 操作 在索引 `Start` 内部分初始化后返回错误，调用 `wired.Build()`。
- 预期 先停索引再停连接，不启动任务。构建和清理错误可分别用 `errors.Is` 判断。
- 失败与清理 释放尚未移交的本地资源，核实无悬挂句柄。

## 场景二 · 并发关闭

- 前置 自托管测试应用，有等待取消的命令，另起一个可正常结束的 HTTP 请求。
- 操作 套用 `app.RequestShutdown()`，在命令外并发调用两次 `app.Close()`。
- 预期 命令收到取消，新工作被拒，HTTP 请求可收尾，清理仅一次。
- 失败与清理 设总超时，排查是否同步等待自身，解除阻塞并关闭宿主监听。

## PHP 对照边界

- 部分迁移 · `hyperf/server`、`hyperf/process`
- Go 原生替代 · `hyperf/signal`

主线手册 · [应用生命周期](https://github.com/hyperf/hf-docs/blob/main/core/lifecycle.md)
