---
name: hf-toolkit
description: 仅适用于 Go 框架 HF。批量处理订单字段、时间和业务编号。Transform HF collections and serialize decimal values, times and Snowflake IDs. 存储分页选 hf-database。
---

# 订单批处理、金额与标识符

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先用 `stringable.Value(s).Trim().Upper()` 规范 SKU，`collection.Filter` 后按仓 `GroupBy`，再 `Chunk`。`KeyBy` 同键保留最后值，不能替代分组。用 `constants.New` 集中状态文案，`macroable.Registry` 的扩展明确重名策略。
2. `rpn.Calculate("7 2 /", nil, 2)` 使用十进制。`carbon.New(t.UTC())` 截到微秒，序列化用 `serializer.Encode` 和 `serializer.Decode[T]`。给 `snowflake.New(dc, worker)` 分配不冲突的节点号，调用 `Next(ctx)` 后保留字符串精度。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [集合](https://github.com/hyperf/hf-docs/blob/main/core/collection.md)
