---
name: hf-schedule
description: 仅适用于 Go 框架 HF。部署多实例定时结算与依赖任务。Schedule HF cron slots, backfill missed ticks and limit DAG workers. 异步消息重放选 hf-queue。
---

# 跨实例时刻与依赖任务

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 按 `schedule.Config.Zone` 和业务日历选时区。普通 Job 的租约仅挡重叠，跨实例同一时刻去重用 `schedule.NewSlotJob` 加 Redis 和完成记录保留期。`Run` 只等未来时刻，补跑用 `RunAt` 指定已到达且匹配规则的整秒，幂等键含 UTC 时刻。
2. 独立任务用 `task.New`、`task.Submit` 和 Shutdown，依赖任务用 `dag.New`、`dag.Node.DependsOn` 和 Run，限制总并发。续租失败响应取消并核对副作用。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [定时任务](https://github.com/hyperf/hf-docs/blob/main/services/scheduler.md)
