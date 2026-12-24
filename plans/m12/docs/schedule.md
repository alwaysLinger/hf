# M12 · 多实例定时任务

[实现](../../../src/schedule/slot.go) · [租约](../../../src/schedule/lease.go) · [Redis 与跨进程测试](../../../src/schedule/slot_live_test.go) · [Hyperf v3.2.9 定时任务文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/crontab.md)

普通 `schedule.Job` 用本地互斥和可选的 Redis 租约阻止并发执行。任务提前完成时，晚到的调度器仍可能取得已释放的锁。需要屏蔽这类重复触发时，使用 `schedule.SlotJob`，按计划执行的 UTC 秒在 Redis 保存完成记录。

## 定时投递

~~~go
func billing(r *redis.Client, publisher queue.Publisher) (*schedule.SlotJob, error) {
    return schedule.NewSlotPublisher(schedule.Config{
        Name:     "billing-shenzhen",
        Rule:     "0 9 * * *",
        Zone:     "Asia/Shanghai",
        Redis:    r,
        LeaseKey: "app:cron:billing-shenzhen",
        TTL:      30 * time.Second,
    }, 24*time.Hour, publisher, "invoice", map[string]string{"area": "sz"})
}
~~~

示例使用 `time`、`github.com/redis/go-redis/v9` 和仓库里的 [queue](../../../src/queue)、[schedule](../../../src/schedule)。各副本配置相同的规则、时区、名称和专用租约键。名称在目标队列内应唯一，最多 234 字节。载荷在构造时编码为 JSON。调用方管理 Redis 和投递器的生命周期。

- 在每个实例启动 `job.Run(ctx)`。触发命中时，消息 ID 由调度名称和计划时刻的 Unix 秒组成，例如 `billing-shenzhen:1798074000`。失败后补跑同一时刻仍使用同一 ID。
- 使用 [reliable.Queue](../../../src/queue/reliable/queue.go) 时，调度成功表示队列接受投递，消费和转发仍需要运行队列的处理循环。调度任务发布结束即可释放租约，下游业务可能仍在执行。业务并发控制和幂等处理要在消费端另行实现。
- 需要在载荷中带上计划时刻，或要直接执行业务回调时，使用 `schedule.NewSlotJob(cfg, retention, func(ctx context.Context, tick time.Time) error { ... })`。回调拿到 UTC 计划时刻，长操作需要响应取消。
- `job.RunAt(ctx, tick)` 用于显式补跑。传入已到达且符合规则的整秒，例如历史日期上海时间上午九点，先用 `time.Parse(time.RFC3339, "2025-12-24T09:00:00+08:00")` 解析并检查错误。循环只等未来触发，不会扫描停机期间的计划。

## 成功、失败与恢复

| 条件 | 单次调用 | 后续行为 |
| --- | --- | --- |
| 同一任务正在运行 | `ErrOverlap` | `Run` 跳过本次触发，防止相邻时刻重叠 |
| 同一时刻的完成记录仍在 | `ErrSlotDone` | `Run` 跳过，晚到的实例不会再次调用回调 |
| 持有者成功返回 | `nil` | Redis 脚本校验持有者，写入完成记录并释放租约 |
| 业务错误、panic 或执行中取消 | 返回错误 | 不写成功记录，尝试释放本方租约，循环退出。排查后可显式补跑 |
| 续租失败或持有者被替换 | 可用 `errors.Is(err, schedule.ErrLeaseLost)` 判断 | 取消回调。旧持有者无法为新持有者写入成功记录或删除其租约 |
| 进程在执行中退出 | 原调用中断 | 租约过期后，其他进程可显式补跑尚未完成的时刻 |

租约 `TTL` 至少 3 毫秒，完成记录的 `retention` 至少 1 秒，均要求整毫秒。调度器按租约时长的约三分之一周期续租。完成键使用 `<LeaseKey>:done:<Unix秒>`，与租约键共用专用命名空间。保留期从记录写入时开始，过期后允许同一时刻再次执行。按补跑窗口和触发频率设置保留期，每秒一次且保留一天的任务会产生约 86,400 个完成键。

Redis 脚本只保证同一实例内的记录与租约操作原子执行。消息送达后进程可能在记录完成前崩溃，或 Redis 已提交但客户端收不到确认。补跑前请核对目标队列状态，使用稳定 ID 和业务唯一约束处理重复。Redis 故障切换、键被驱逐、跨系统事务和业务副作用恰好一次不在本次验证范围内。

## 与 Hyperf 的差异

[Parser](https://github.com/hyperf/hyperf/blob/v3.2.9/src/crontab/src/Parser.php) 的五段、六段数字规则沿用已有兼容模式。`Times` 保留秒列表顺序和重复值，实际调度会排序、合并同一时刻。夏令时回拨时，两个本地时间相同但 UTC 不同的时刻可以分别执行。Go 在启动后等待下一个未来触发点，六段规则可命中当前分钟剩余秒数。

Hyperf 的 [RedisTaskMutex](https://github.com/hyperf/hyperf/blob/v3.2.9/src/crontab/src/Mutex/RedisTaskMutex.php) 与 [RedisServerMutex](https://github.com/hyperf/hyperf/blob/v3.2.9/src/crontab/src/Mutex/RedisServerMutex.php) 分别处理任务互斥和服务器选择。Go 各副本按时刻竞争执行权，下一时刻的执行者可以改变。PHP 实测限定于解析器，租约、竞争与恢复均为 Go 连接真实 Redis 的独立验证。

~~~bash
go test -race -count=1 -run '^TestSlot' ./src/schedule
M12_REDIS=1 HF_M12_REDIS_ADDR=127.0.0.1:16379 \
  go test -race -count=1 -v -run '^TestLiveSlot' ./src/schedule
M12_PHP=1 go test -race -count=1 -v -run '^TestHyperfSlot$' ./src/schedule
~~~

Redis 用例使用独立随机键和回环地址，其中一项会启动测试子进程并在回调中终止它。PHP 用例须先指定 [M2 隔离运行时](../../../src/archive/m2/verify/php-runtime/setup.sh) 的绝对路径 `HYPERF_PHP_HOME`，通过[已有脚本](../../../src/labs/scheduler/reference.php)重新执行 18 组解析样本。
