# 按优先级分发类型事件的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/kernel.Publish`，核对事件总线类型与 payload 形态。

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
