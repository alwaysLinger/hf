# 并行调用与请求数据隔离

并行查库存和价格如何传递请求信息？共享服务生命周期选 [hf-di](hf-di.md)。

Propagate HF context, deadlines and cancellation across parallel tasks.

## 实施步骤

1. 从 `r.Context()` 或入口 ctx 派生。用 `contextx.Set(ctx, "tenant", id)` 并检查错误。`invocation.Parallel(ctx, 2, []string{"tenant"}, stock, price)` 只浅复制选中键，切片和映射需另做副本。子任务有独立数据区及作用域。
2. 用 `context.WithTimeout` 限制下游并确保 cancel，返回独立数据，别泄漏即将关闭的资源。`GetOrSet` 的函数可能并发执行多次，需单次初始化时选作用域工厂。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/invocation.Parallel`，核对并发限制、复制键列表和任务的返回类型。

## 场景一 · 并行查询

- 前置 两个不同租户请求，库存与价格函数均接收子上下文。
- 操作 子函数用 `contextx.Get(child, "tenant", "")` 读取，写入各自标签并让后提交者先完成。
- 预期 结果仍按提交顺序，本地标签不污染父调用和另一请求。
- 失败与清理 用 `go test -race ./...` 定位共享可变对象，等待所有任务退出。

## 场景二 · 单路超时

- 前置 屏障确认两任务已开始，给库存调用短期限。
- 操作 让库存函数返回 `context.DeadlineExceeded`，价格函数阻塞等待 `child.Done()`，记录清理时点。
- 预期 价格收到取消，整体无部分结果，清理完成后才返回含任务错误的结果。
- 失败与清理 设置测试总超时防挂起，主动取消父上下文并释放自建作用域。

## PHP 对照边界

- 部分迁移 · `hyperf/context`
- Go 原生替代 · `hyperf/coroutine`、`hyperf/coordinator`、`hyperf/super-globals`

主线手册 · [调用上下文与并行任务](https://github.com/hyperf/hf-docs/blob/main/core/context.md)
