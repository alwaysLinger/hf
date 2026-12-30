# 按优先级分发类型事件

订单完成后按顺序通知多个处理器？需要持久化重试选 [hf-queue](hf-queue.md)。

Dispatch an HF event in listener order and stop propagation.

## 实施步骤

1. 用 `hf make listener note` 查看事件与监听器声明。在 `//hyperf:event` 具名结构体上定义业务 ID，处理函数用 `//hyperf:listen 50`。`hf generate .` 后按 `hf describe listeners --json` 核对次序。
2. 注入 `*event.NamedDispatcher`，用 `kernel.Publish(ctx, bus, e)` 传非空事件指针。同步执行，高优先级在先，同分按注册顺序。错误会中断，已完成的外部动作不会自动撤销。重复通知用业务键约束。
3. 共享构造函数与绑定回调中不要向应用总线发事件。绑定完成前发布会返回错误，框架不会重放。将发布移到 Boot 监听器或合适的 Start 回调，核对首次和后续调用的监听次数。独立总线仍按具体名缓存首次分发的队列。

单测可用 `github.com/hyperf/hf/hftest/fake` 的 `fake.NewEvents(name)` 创建独立总线，检查错误后传 `seen.Bus()`。计数监听器优先级为 0。用 `seen.Count(name)` 同时检查次数与登记状态。生成应用要在首次分发前声明测试监听器，并重新生成装配，保留现有总线。

`DispatchLazy` 按冻结后的监听器列表决定是否构造载荷。没有监听器也会冻结注册。构造器同步执行，不能把必需的业务副作用放进去。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/kernel.Publish`，核对事件总线类型与 payload 形态。

## 场景一 · 审计先行

- 前置 订单事件有 Steps 切片，两个监听器分别追加 audit、notify。
- 操作 指定优先级 50、10，从测试命令调用 `kernel.Publish(ctx, bus, e)` 后检查切片。
- 预期 同一指针记录 audit 后接 notify，顺序与声明一致。
- 失败与清理 检查事件类型和优先级，清除测试记录。

## 场景二 · 中止与失败

- 前置 第一个监听器可设置停止标志或返回哨兵错误，第二个只计数。
- 操作 让事件实现 `IsPropagationStopped() bool`，分别触发停止和错误。
- 预期 两次都不进入第二个监听器，仅错误路径返回错误。第一次产生的记录仍在。
- 失败与清理 禁止整链盲重试，清除测试标志与合成记录。

## PHP 对照边界

- 部分迁移 · `hyperf/event`

主线手册 · [事件与监听器](https://github.com/hyperf/hf-docs/blob/main/core/events.md)
