# 代理进度、业务账本与迟到确认

换主后旧消费者会覆盖已提交进度吗？普通任务配置选 [hf-queue](hf-queue.md)。

Reconcile lost XACK replies and stale HF consumer offsets after failover.

## 实施步骤

1. 记录消息 ID、内容摘要、尝试、所有者、提交和确认。业务账本以 ID 唯一，外部副作用另做下游幂等或可恢复投递。按 ID 逐项求差，不能以总数相等或 ACK 成功证明无重复。
2. Redis 专用单组流看 `redisstream.NewExclusive` 与 `ErrLost`。Kafka 用 `ConsumeRebalancing`，撤销分区后取消旧处理器，核对已提交下一偏移。JetStream 迟到 ACK 仍可能被接收，不能当作所有权证明。
3. [事务 Outbox](hf-queue.md) 用 MySQL 的 `hf_jobs` 对账。发布结果未知时核对 `sends` 和 `next_at`，未收到回执的任务到期后可再次领取。相同 ID 但内容冲突时隔离 `outbox.ErrMismatch`。核实业务效果后，仅重放 `dead` 或 `exhausted`。按代审批使用 `Store.ReplayAt`，旧流程只按 ID 调用 `Store.Replay`，确认代次递增且旧代投递不再生效。外部消息按逻辑订阅者另用 `Store.Inbox` 和 `hf_inbox`。

仅在单组独占、权限齐备的流启用自动回收。停写并核对历史记录后切换。跟踪 `XLEN`、`XPENDING`、`XINFO CONSUMERS` 和结果 TTL。退出清理失败应告警，确认消费者已停且没有待确认项再手工移除。

使用按代审批的 `store.ReplayAt(ctx, id, generation)` 时，先判断 `errors.Is(err, outbox.ErrReplayConflict)`，再判断 `outbox.ErrNotReplayable`。发生冲突就重新对账并申请审批，禁止回退为按 ID 重试。数据库错误与未知回执需查主库。审批期间不可删除后复用 ID。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/queue/redisstream.NewExclusive`，核实专用流所有权及消费组限制。

## 场景一 · XACK 已执行但响应丢失

- 前置 专用 Redis 流、独立账本和可控代理，确认逻辑可能封装在脚本中。
- 操作 业务提交后让代理仅截断确认成功回复，独立连接核对 `XPENDING` 和账本，再模拟重复投递同业务 ID。
- 预期 先证明服务端已确认，才能称为丢回执。账本及合成下游各一笔，缺证据只记结果未知。
- 失败与清理 撤除代理，保存脱敏时间线，确认无未决项再回收流与账本。

## 场景二 · 分区交接

- 前置 隔离 Kafka 消费组，同分区连续两条记录，两个消费者。
- 操作 阻塞旧处理器，触发分区重分配，待新成员接管和提交后放行旧处理器，核对 `kafka.ErrRevoked` 与组偏移。
- 预期 旧调用收到取消，已撤销结果不能提交。新进度不回退，重复交付无二次入账。
- 失败与清理 区分代理换主与组撤销，不手调偏移，停止消费者并清理测试组。

主线手册 · [异步队列](https://github.com/hyperf/hf-docs/blob/main/services/queue.md) · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md)
