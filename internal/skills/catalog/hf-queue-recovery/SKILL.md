---
name: hf-queue-recovery
description: 仅适用于 Go 框架 HF。换主后旧消费者会覆盖已提交进度吗？Reconcile lost XACK replies and stale HF consumer offsets after failover. 普通任务配置选 hf-queue。
---

# 代理进度、业务账本与迟到确认

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 记录消息 ID、内容摘要、尝试、所有者、提交和确认。业务账本以 ID 唯一，外部副作用另做下游幂等或可恢复投递。按 ID 逐项求差，不能以总数相等或 ACK 成功证明无重复。
2. Redis 专用单组流看 `redisstream.NewExclusive` 与 `ErrLost`。Kafka 用 `ConsumeRebalancing`，撤销分区后取消旧处理器，核对已提交下一偏移。JetStream 迟到 ACK 仍可能被接收，不能当作所有权证明。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [异步队列](https://github.com/hyperf/hf-docs/blob/main/services/queue.md) · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md)
