---
name: hf-events
description: 仅适用于 Go 框架 HF。订单完成后按顺序通知多个处理器。Dispatch an HF event in listener order and stop propagation. 需要持久化重试选 hf-queue。
---

# 按优先级分发类型事件

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 用 `hf make listener note` 查看事件与监听器声明。在 `//hyperf:event` 具名结构体上定义业务 ID，处理函数用 `//hyperf:listen 50`。`hf generate .` 后按 `hf describe listeners --json` 核对次序。
2. 注入 `*event.NamedDispatcher`，用 `kernel.Publish(ctx, bus, e)` 传非空事件指针。同步执行，高优先级在先，同分按注册顺序。错误会中断，已完成的外部动作不会自动撤销。重复通知用业务键约束。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [事件与监听器](https://github.com/hyperf/hf-docs/blob/main/core/events.md)
