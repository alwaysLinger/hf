# RabbitMQ 原始消息发布与消息代理选型

为消息消费选择合适的代理？账本与旧消费者确认选 [hf-queue-recovery](hf-queue-recovery.md)。

Select RabbitMQ, Kafka, NATS JetStream or NSQ for HF consumers.

## 实施步骤

1. 先查驱动版本。最小应用用 `hf new --with rabbit` 随附 RabbitMQ 适配器和 AMQP 依赖。只选 `queue` 提供 Redis 队列。RabbitMQ 用 `rabbit.NewWithDeadLetter` 区分发布确认、成功 ACK 和永久失败拒收。Kafka 用 `kafka.New`，需要交接时允许取消处理器可选 `ConsumeRebalancing`，按分区核对下一偏移。
2. NATS JetStream 预建流及显式确认的持久消费者，按 AckWait 核对重投和 AckFloor。NSQ 用 `nsq.NewWithLookupd` 发现消费节点，发布仍走固定地址。四者都要稳定消息 ID、先提交业务、再确认、停消费后关驱动。
3. 向已有 RabbitMQ 交换机写入原始消息时用 `rabbit.NewPublisher`，逐条传路由键和 `amqp.Publishing`，无需声明队列。`Confirm` 等待发布确认，启用 `Mandatory` 时必须同时启用确认。发送途中取消会中断连接，后续另建发布器，结果未知时先对账。
4. 需要持久化 topic 交换机时用 `rabbit.NewPublisherWithOptions` 并显式选 `DeclareDurableTopic`，先核对配置权限和已有交换机类型。仅在 `Confirm` 和 `Mandatory` 都关闭时选 `ReuseChannel`，观察异步错误。用 `CloseTimeout` 限制空闲连接的关闭等待。

RabbitMQ 任务驱动收发各用一条连接，发送被取消后下次显式发布会重新建立发布连接。NSQ 发布串行，含排队在内最长 6 秒，拨号和单次写入另限 1 秒。中途失去确认时先检查 `errors.Is(err, queue.ErrPublishUnknown)`，核对代理和业务回执，不能仅根据超时就重发。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/queue/nsq.NewWithLookupd`，区分传给发现端与发布端的地址。

纯发布场景用 `rabbit.NewPublisher` 向独立 topic 交换机的两条路由各发一次。分别检查消息体字节、内容类型、持久化属性及各队列条数。开启强制路由和确认后，未绑定的路由应返回 `rabbit.ErrUnroutable`。先排空应用缓冲，再关闭发布器。

## 场景一 · 确认与持久接管

- 前置 获准的独立 RabbitMQ 死信队列、Kafka 分区、复制的 JetStream 流，逐一实测。
- 操作 Rabbit 处理器返回 `queue.Permanent(err)` 查死信。另测暂时失败叠加释放 `queue.ErrPermanent` 应重新投递，原生死信队列不应增加。Kafka 和 NATS 各投 A、B，确认 A 后切主，恢复原订阅。
- 预期 逐代理记录确认、持久位置和 B 的接收 ID，区分重复与丢失。缺环境单列未测。
- 失败与清理 先核对选主与复制，停止消费、恢复拓扑，仅清理测试主题。

## 场景二 · 发现与节点持久性

- 前置 两个 nsqd 及 lookupd，持久主题和 Channel 已在各节点创建。
- 操作 启动 `d.Consume(ctx, handle)` 后注册第二个节点，分别发布不同 ID，再停第一个节点。
- 预期 第二节点仍可消费，第一个节点积压需其自身恢复，未确认发布不能自动改地址重发。
- 失败与清理 核对通告地址，恢复节点并对账，取消消费后关闭驱动。

## PHP 对照边界

- 部分迁移 · `hyperf/amqp`、`hyperf/kafka`、`hyperf/nats`、`hyperf/nsq`

主线手册 · [Kafka、NATS 与 NSQ](https://github.com/hyperf/hf-docs/blob/main/services/brokers.md) · [异步队列](https://github.com/hyperf/hf-docs/blob/main/services/queue.md)
