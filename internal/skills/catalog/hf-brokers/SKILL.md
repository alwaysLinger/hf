---
name: hf-brokers
description: 仅适用于 Go 框架 HF。RabbitMQ 原始消息发布。为消息消费选择合适的代理。Select RabbitMQ, Kafka, NATS JetStream or NSQ for HF consumers. 账本与旧消费者确认选 hf-queue-recovery。
---

# 按消费语义选择消息代理

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先查固定模块驱动，随附运行时可能缺少网络适配器。RabbitMQ 用 `rabbit.NewWithDeadLetter` 区分发布确认、成功 ACK 和永久失败拒收。Kafka 用 `kafka.New`，需要交接时允许取消处理器可选 `ConsumeRebalancing`，按分区核对下一偏移。
2. NATS JetStream 预建流及显式确认的持久消费者，按 AckWait 核对重投和 AckFloor。NSQ 用 `nsq.NewWithLookupd` 发现消费节点，发布仍走固定地址。四者都要稳定消息 ID、先提交业务、再确认、停消费后关驱动。
3. 向已有 RabbitMQ 交换机写入原始消息时用 `rabbit.NewPublisher`，逐条传路由键和 `amqp.Publishing`，无需声明队列。`Confirm` 等待发布确认，启用 `Mandatory` 时必须同时启用确认。发送途中取消会中断连接，后续另建发布器，结果未知时先对账。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [Kafka、NATS 与 NSQ](https://github.com/hyperf/hf-docs/blob/main/services/brokers.md) · [异步队列](https://github.com/hyperf/hf-docs/blob/main/services/queue.md)
