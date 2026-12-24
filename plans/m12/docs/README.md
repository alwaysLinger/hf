# M12 · 异步任务与多实例调度

[验收报告](../README.md) · [组件矩阵](../Hyperf_Go_M12_108组件迁移进度.csv) · [生成任务、消费者和命令](cli.md) · [三种驱动](drivers.md) · [多实例调度](schedule.md) · [进程退出实验](crash.md)

需要先试用命令行时，运行 `make jobs`。它在新项目中生成两种任务、两个消费者和两个命令，移动目录后离线编译并运行。需要跨进程保留任务进度时，使用主模块里的 [reliable.Queue](../../../src/queue/reliable/queue.go)。原有 [queue.Worker](../../../src/queue/worker.go)、[MySQL 事务 outbox](../../../src/queue/outbox/outbox.go) 和 `shop worker` 保留。

## 选择接入路径

| 需求 | 入口 | 持久状态 |
| --- | --- | --- |
| 生成任务、用户命令和消费模板 | [hf make](cli.md) | 默认示例使用本地目录，命令行传递一条 JSON 消息 |
| 已有驱动直接消费业务消息 | `queue.Register`、`queue.Worker.Run` | 失败重投遵循驱动，Worker 内的尝试次数按每次交付计算 |
| 延迟执行、跨进程累计失败和重放 | [reliable.Queue](../../../src/queue/reliable/worker.go) | Redis 保存消息、进度和死信。Redis Streams、RabbitMQ 或 Kafka 传递领取凭据 |
| 同一时刻只投递一个定时任务 | [schedule.NewSlotPublisher](schedule.md) | 共享 Redis 租约和按计划 UTC 秒记录的完成标记 |
| 业务 SQL 与投递记录同时提交 | [M4-B 事务 outbox](../../m4-b/docs/README.md) | 业务库内的事务记录。直接写入 Redis 无法保证与 MySQL 同时提交 |

## 注册与消费

下面的函数接收调用方创建的 Redis 客户端和 [queue.Driver](drivers.md)，以及业务函数 `send`。驱动需要独立目的地，所有副本使用相同 Redis 和前缀。一个 `Run` 同时转发到期任务和消费消息，处理器按一次业务尝试配置。

~~~go
func notifications(rc *redis.Client, driver queue.Driver,
    send func(context.Context, string, string) error) (*reliable.Queue, error) {
    var registry queue.Registry
    if err := queue.Register(&registry, "order.notify", send); err != nil {
        return nil, err
    }
    worker, err := queue.NewWorker(&registry, queue.Policy{})
    if err != nil {
        return nil, err
    }
    cfg := reliable.Config{
        Redis: rc, Prefix: "orders.notify", Driver: driver, Handler: worker.Handle,
        Timeout: 3*time.Second, Lease: 10*time.Second, Retention: 48*time.Hour,
    }
    return reliable.New(cfg.WithHyperfRetries(2, time.Second, 5*time.Second))
}
~~~

依赖包括 `context`、`time`、`github.com/redis/go-redis/v9`、`github.com/huangdijia/hyperf-go/src/queue` 及其 `reliable` 子包。纯投递端可同时省略 `Driver` 和 `Handler`，此时不需要连接 RabbitMQ 或 Kafka。网络驱动和调度属于主模块依赖，精简离线运行时只内嵌通用消息与 Worker。使用离线生成器时可参考[模块升级步骤](../../m7/docs/release.md)。

~~~go
func enqueue(ctx context.Context, q *reliable.Queue, orderID string) error {
    m, err := queue.NewMessage("notify:"+orderID, "order.notify", orderID)
    if err != nil {
        return err
    }
    return q.Dispatch(ctx, m, 30*time.Second)
}
~~~

- 启动 `q.Run(ctx, 100*time.Millisecond, 64)`。停机时先取消上下文，等待处理器和转发循环退出，再关闭驱动与 Redis。驱动出错会停止两个循环并向上返回，应用负责重启。也可以在不同进程分别循环调用 `Pump` 与运行 `Consume`。
- `Publish` 等价于零延迟 `Dispatch`。返回成功表示 Redis 已接收记录。相同 ID 和相同编码内容重复投递保留原状态，包括首次到期时间。不同内容返回 `ErrConflict`。初次消息的 `Generation` 必须为 0。
- `Attempts` 包含首次执行。`WithHyperfRetries(2, ...)` 对应总共 3 次。`RetryDelays` 按已失败次数取间隔，超出范围沿用末项。无列表时使用 `Backoff`，转换方法显式传入的空列表按 PHP 空数组逻辑取 10 秒。首次投递会保存尝试上限和间隔配置，替换进程不会重置。外层已有可靠重试时，内层 Worker 只尝试一次，避免次数相乘。
- `Timeout` 依赖业务配合取消。`Lease` 大于该值，兼作等待发布回执和执行所有权的上限。`Retention` 至少为一个租期，按消息保留与允许运维重放的时间窗设置。时间参数使用整毫秒。生产环境还需为操作耗时、网络和调度延迟留余量。

## 任务状态与异常

~~~mermaid
stateDiagram-v2
    [*] --> scheduled
    scheduled --> publishing: 到期领取
    publishing --> published: 发布确认
    publishing --> running: 消费先抵达
    published --> running: 领取凭据有效
    published --> publishing: 未消费且超过租期
    running --> scheduled: 可重试失败
    running --> publishing: 租期到期且仍有预算
    running --> dead: 永久失败或预算用尽
    dead --> scheduled: 显式重放
    running --> done: 成功
    done --> [*]: 保留期结束
~~~

[状态转换脚本](../../../src/queue/reliable/transition.lua)使用 Redis 时间。发布结果不明时，转发器在租期到期后可再次投递同一尝试的凭据。只有开始执行才消耗次数。到达执行上限后，失联任务由下一次 `Pump` 归入死信。晚到的旧持有者无法覆盖新结果。执行期内出现重复消息，或完成记录已到期、重放代次已改变时，旧凭据不会触发业务回调。

- `Lookup(ctx, id)` 查询状态、尝试次数和失败分类。`NextAt` 在待执行阶段表示到期时间，在发布或执行阶段表示下一次可回收时间。终态为零值。失败分类不保存原始异常文本。
- `Dead(ctx, limit)` 返回最早的一批死信 ID，批量上限 1,000。修复业务原因后用 `Replay(ctx, id)` 重放。重放只接受当前死信，增加代次并清零尝试次数。多个进程同时重放同一代次只有一个成功。死信保留到重放，应安排监控和处理。
- 队列允许重复交付。业务必须按稳定 ID 幂等，特别是写入成功但进程尚未确认时。租期到期后仍在运行的旧回调可能与接管者重叠。见[崩溃复测](crash.md)。独占锁只能保护协调状态。
- Redis 是协调状态的唯一来源。丢失 Redis 数据后，单靠代理中的凭据无法重建消息。应隔离命名空间，配置持久化、容量和过期策略。当前实现仅验证单节点，未覆盖 Redis Cluster 和故障切换。

## 在同一个 shop 应用中运行

[订单回执模块](../../../src/modules/checkout/receipts.go)依赖现有 MySQL 订单表和 Redis，使用隔离测试实例。`make jobs-live` 初始化所需表、构建 `shop`，自动完成订单补录、死信重放、两实例竞争及关闭检查。手工操作时先准备相同的本地测试库，在各进程中使用一致的配置。

~~~bash
export GOWORK=off HF_JOB_DRIVER=redis HF_JOB_RULE='* * * * * *'
go build -o /tmp/hf-shop ./src/cmd/shop
/tmp/hf-shop jobs work
~~~

在另一终端使用同一组环境变量。下列命令假定 42 号订单尚未入库。确认死信后先通过原有 HTTP 接口补录订单，再执行重放。完整请求见[演练脚本](../../../scripts/m12-flow.py)。

~~~bash
/tmp/hf-shop jobs enqueue 42 2s
/tmp/hf-shop jobs status receipt:42
/tmp/hf-shop jobs dead
/tmp/hf-shop jobs replay receipt:42
/tmp/hf-shop jobs schedule
~~~

`jobs schedule` 按规则投递订单计数，附加一个符合规则的历史 Unix 秒可显式补跑。相同计划时刻在完成标记有效期内只会成功一次。计数与回执示例将结果用 `SETNX` 保留 24 小时，成功去重记录保留 48 小时。切换驱动时使用 `HF_JOB_DRIVER=rabbit` 或 `kafka`，并在工作进程配置 `HF_JOB_ENDPOINT`。示例按驱动名隔离前缀，切换前先排空旧队列。Kafka 示例需事先建立 `hf.receipts` 主题。M4-B 的 `hf.audit` 继续处理原始审计消息。

## 对照依据

使用 [Hyperf 在线文档](https://hyperf.wiki/3.2/) 和 v3.2.9 的[异步队列说明](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/async-queue.md)、[JobMessage](https://github.com/hyperf/hyperf/blob/v3.2.9/src/async-queue/src/JobMessage.php)、[RedisDriver](https://github.com/hyperf/hyperf/blob/v3.2.9/src/async-queue/src/Driver/RedisDriver.php)、[定时任务](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/crontab.md)。PHP 对照调用真实的计数、间隔和解析方法。Go 的消息格式、Redis 键和确认流程独立实现。
