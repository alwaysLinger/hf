---
name: hf-context
description: 仅适用于 Go 框架 HF。并行查库存和价格如何传递请求信息？Propagate HF context, deadlines and cancellation across parallel tasks. 共享服务生命周期选 hf-di。
---

# 并行调用与请求数据隔离

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 从 `r.Context()` 或入口 ctx 派生。用 `contextx.Set(ctx, "tenant", id)` 并检查错误。`invocation.Parallel(ctx, 2, []string{"tenant"}, stock, price)` 只浅复制选中键，切片和映射需另做副本。子任务有独立数据区及作用域。
2. 用 `context.WithTimeout` 限制下游并确保 cancel，返回独立数据，别泄漏即将关闭的资源。`GetOrSet` 的函数可能并发执行多次，需单次初始化时选作用域工厂。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [调用上下文与并行任务](https://github.com/hyperf/hf-docs/blob/main/core/context.md)
