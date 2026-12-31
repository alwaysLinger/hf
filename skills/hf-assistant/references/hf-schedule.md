# 跨实例时刻与依赖任务

部署多实例定时结算与依赖任务？异步消息重放选 [hf-queue](hf-queue.md)。

Schedule HF cron slots, backfill missed ticks and limit DAG workers.

## 实施步骤

1. 按 `schedule.Config.Zone` 和业务日历选时区。普通 Job 的租约仅挡重叠，跨实例同一时刻去重用 `schedule.NewSlotJob` 加 Redis 和完成记录保留期。`Run` 只等未来时刻，补跑用 `RunAt` 指定已到达且匹配规则的整秒，幂等键含 UTC 时刻。
2. 独立任务用 `task.New`、`task.Submit` 和 Shutdown，依赖任务用 `dag.New`、`dag.Node.DependsOn` 和 Run，限制总并发。续租失败响应取消并核对副作用。

单进程选 `hf new --with schedule-local timer`。在应用根目录运行 `hf run schedule --once` 应输出 `tick`。用 `HF_CFG__SCHEDULE__RULE='* * * * * *' hf run schedule` 验证真实触发并中断退出。此模式仍编译 go-redis，无需连接 Redis，每个实例各自触发。要投递示例任务，改选 `schedule` 并单独运行 `worker`。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/schedule.SlotJob.RunAt`，确认补跑时刻需符合当前计划。

按手册“验证重复触发和停机”用上海时间 09:00 和同日 UTC 01:00 补跑同一时刻。让一个实例持有租约，另一个应收到 `schedule.ErrOverlap`。取消前者并等待退出后可再补跑，成功后在保留期内重复触发应得到 `schedule.ErrSlotDone`。任务退出后再关闭 Redis 客户端。

## 场景一 · 双实例补跑

- 前置 独立 Redis 租约及完成键，两实例共享同一计划。
- 操作 同时 `job.RunAt(ctx, tick)`，成功后同一时刻再跑，并试未来时刻。另选夏令时回拨样本。
- 预期 同一时刻只生效一次，已完成返回 `schedule.ErrSlotDone`，未来触发被拒。回拨时核对两个 UTC 值。
- 失败与清理 查租约与完成记录，过期重试前对账，停止任务并回收测试键。

## 场景二 · 上游失败

- 前置 A 和 B 并行，C 依赖两者，处理器可取消。
- 操作 `dag.New(2, a, b, c)` 后让 A 失败，B 等待取消，记录 C 调用次数。另测环形声明。
- 预期 返回上游错误，C 不执行，已启动任务收尾，依赖环被拒。
- 失败与清理 设置总超时，解除屏障，关闭自建任务池并检查残留。

## PHP 对照边界

- 部分迁移 · `hyperf/crontab`、`hyperf/task`、`hyperf/dag`

主线手册 · [定时任务](https://github.com/hyperf/hf-docs/blob/main/services/scheduler.md)
