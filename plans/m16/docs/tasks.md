# M16 · 字符串任务与秒级调度

[任务实现](../../../src/starter/tasks/tasks.go) · [调度入口](../../../src/starter/tasks/schedule.go) · [Redis 实测](../../../src/starter/tasks/live_test.go) · [可靠队列](../../m12/docs/drivers.md) · [多实例调度](../../m12/docs/schedule.md)

## 接入应用

`tasks.New(client, prefix, rec)` 创建可供多个请求共享的任务服务。应用提供 `*redis.Client` 和可选的 `*telemetry.Recorder`，并负责关闭 Redis。构造函数不连接服务，也不启动后台协程。HTTP 服务、CLI、worker 和调度进程使用同一 Redis 库与应用前缀。前缀为 1 到 94 字节，允许 ASCII 字母、数字及 `._:-`。完整预设还会把同一前缀交给缓存，需限制为 1 到 64 位 ASCII 字母、数字、下划线或短横线。为每个应用和环境分配独立前缀。

| 入口 | 预期行为 |
| --- | --- |
| `Publish(ctx, "order-7", "paid")` | Redis 接受任务后返回。此时 worker 可以尚未启动 |
| `Work(ctx)` | 在独立进程转发到期任务并消费 Redis Streams 的领取凭据，直至取消或发生错误 |
| `Result(ctx, "order-7")` | 成功后返回 `paid`。结果尚未写入或 ID 未知均返回 `ErrNotFound` |
| `Schedule(ctx, "*/5 * * * * *", false)` | 按 UTC 时间从下一个匹配的整秒开始，每 5 秒尝试派发一次 |
| `ScheduleOnce(ctx, rule)` | 校验规则后立即触发当前 UTC 秒，返回本次 ID。用这个 ID 轮询结果，成功值为 `scheduled` |
| `Schedule(ctx, rule, true)` | 采用单次触发语义，仅返回错误 |

`queue` 可独立启用。使用 `schedule` 时需要启用队列并运行 worker。关闭时先取消各循环的上下文，等待它们返回，再关闭 Redis。worker 自行回收本次运行创建的 Stream 驱动。

## 重复派发与失败处理

主动派发的 ID 长度为 1 到 64 字节，以 ASCII 字母或数字起始，后续还允许 `._-`。值为 1 到 4096 字节的 UTF-8 字符串。输入越界或调度规则无效时返回 `ErrInvalid`。调用方可以使用 `errors.Is` 区分错误。

1. 生产者使用 `telemetry.Job` 包装任务。重复提交相同 ID 和相同内容时保留第一次派发的追踪信息。修改内容会返回 `ErrConflict`。请求的截止时间不会传播到后台任务。
2. worker 每 50 毫秒检查一次到期任务，每轮最多取 32 个。单次执行超时 2 秒，租约 5 秒，失败后退避 1 秒。计入首次执行，最多尝试 3 次。永久错误或耗尽次数后进入死信，重复派发不会自动重放。可按 [队列恢复说明](../../m12/docs/drivers.md) 使用同一 `<prefix>:tasks` 队列处理死信。
3. worker 用 Redis `SETNX` 把原字符串写入 `<prefix>:tasks|result|<id>`。确认丢失时可能重复交付，同值重试可以成功，不同值不能覆盖已有结果。此保证仅针对该结果键，扩展为其他业务副作用时应单独实现幂等。
4. 成功任务记录与调度完成标记保留 24 小时。结果键没有过期时间，已确认的 Stream 记录也不会自动清理。每秒一次的调度每天最多新增 86,400 个结果键。上线前需按业务保留要求规划容量、Redis 持久化及清理策略。清理结果会改变长期去重语义。

启用追踪后，可按同一请求 ID 和 trace ID 关联 `producer` → `consumer` → `redis`，对应 `jobs.publish`、`jobs` 和 `jobs.commit`。查询结果单独记录为 `redis` 下的 `jobs.result`。任务值不写入追踪字段。

## 多实例调度

同一前缀共享一个计划。各实例采用相同的五段或六段数字 cron 规则。自动调度以计划时刻生成 `tick:<Unix 秒>`，手动触发以当前时刻生成相同格式的 ID，即使当前时间不在规则窗口内也会尝试派发。主动派发不能使用该保留 ID。

同一时刻已有成功派发记录时，单次触发返回原 ID。另一实例仍持有租约时，单次触发返回 `schedule.ErrOverlap`。自动循环跳过忙碌、已完成及错过的时刻，其他错误使循环退出。调度成功只表示队列已接收消息，需查询结果确认消费成功。

## 复测

仓库根目录执行以下命令。第二条要求隔离的 Redis 监听 `127.0.0.1:16379`，并支持 Redis Streams 和 `XAUTOCLAIM`。两项实测分别使用随机前缀，只删除当前测试创建的命名空间。

~~~bash
GOWORK=off go test -race -count=1 ./src/starter/tasks -run '^TestM16Tasks'
GOWORK=off M16_TASKS_LIVE=1 go test -race -count=1 -v ./src/starter/tasks -run '^TestM16TasksLive'
~~~

- `TestM16TasksLiveDelivery` 先派发并取消请求，再用另一个 Redis 客户端启动 worker。检查并发重投、内容冲突、父子追踪、重复消费、结果无过期时间，以及移除已完成队列记录后重投仍然有效的结果保护。
- `TestM16TasksLiveSchedule` 让两个实例执行同一历史秒，断言第二次不会调用生产者。随后分别读取单次触发的结果和自动循环在未来整秒产生的结果。
