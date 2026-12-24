# M12 · 三种消息驱动与故障恢复

[协调器](../../../src/queue/reliable/queue.go) · [真实传输测试](../../../src/queue/reliable/transport_test.go) · [M4-B 驱动基线](../../m4-b/docs/brokers.md) · [复测脚本](../../../scripts/m12-brokers.sh)

## 接入方式

`reliable.Queue` 把任务正文、下一次执行时间、领取状态及失败记录保存在 Redis。消息驱动只传递任务 ID、代次与领取凭据。使用 RabbitMQ 或 Kafka 时也需要 Redis。为每个逻辑订阅分配独立的 Redis 前缀和消息目的地，同一订阅的多个实例共享配置。不要把原始业务消息与领取凭据混入同一个队列、Stream 或主题。

应用按已有依赖创建任一 `queue.Driver`。三种实现共用以下配置示例，其中 `handle` 每次只执行一次业务尝试。

~~~go
func reports(state *redis.Client, driver queue.Driver, handle queue.Handler) (*reliable.Queue, error) {
    return reliable.New(reliable.Config{
        Redis: state, Prefix: "report-v1", Driver: driver, Handler: handle,
        Attempts: 3, Backoff: 150 * time.Millisecond,
        Timeout: 3 * time.Second, Lease: 5 * time.Second, Retention: time.Hour,
    })
}
~~~

导入 `time`、`github.com/redis/go-redis/v9`、`github.com/huangdijia/hyperf-go/src/queue` 和 `github.com/huangdijia/hyperf-go/src/queue/reliable`。这条链路需要模块依赖。离线脚手架的标准库示例见 [CLI 指南](cli.md)。

| 驱动 | 目的地配置 | 验证确认结果 |
| --- | --- | --- |
| [Redis Streams](../../../src/queue/redisstream/redis.go) | `redisstream.New` 借用 Redis 客户端。配置独立的 Stream、消费者组和空闲领取时间 | `XLEN` 为 6，`XPENDING` 为 0。已确认的记录仍保留在 Stream 中 |
| [RabbitMQ](../../../src/queue/rabbit/rabbit.go) | `rabbit.New` 使用专用队列。默认通过默认交换机按队列名发布，等待确认并检查不可路由退回 | 关闭消费者连接后另建连接检查队列，待消费数 0，消费者数 0 |
| [Kafka](../../../src/queue/kafka/kafka.go) | `kafka.New` 使用单独的主题和消费组。提前创建主题，按任务 ID 选择分区 | 测试主题只有一个分区，消费组提交的下一位点为 6 |

生产者调用 `q.Dispatch(ctx, msg, delay)`。成功表示 Redis 已接收任务。后台调用 `q.Run(ctx, interval, limit)` 持续发布到期任务并消费。也可以独立运行 `Pump` 与 `Consume`。退出时先取消上下文，等待消费者和发布循环返回，再由应用关闭驱动及 Redis 连接。多个订阅不要复用同一个正在消费的驱动实例。

## 每种驱动都执行的场景

1. 重复提交相同的延迟任务 `retry`，延迟 300 毫秒。第一次业务调用返回可重试错误，按 150 毫秒退避，第二次执行成功。再次发送已完成的领取凭据，确认不会重复执行。
2. 提交任务 `park`，处理器返回 `queue.Permanent`，第一次执行后进入死信。显式 `Replay` 让代次从 0 变为 1，尝试计数归零。先重发第 0 代的旧凭据，检查任务仍待执行，再发布第 1 代凭据并完成。
3. 停止消费，复核上表中的中间件状态以及全部实际调用。每种驱动收到 6 条消息，业务处理器只执行 4 次，顺序为 `retry/0`、`retry/0`、`park/0`、`park/1`。两个副本均通过真实驱动重新发布，模拟重复送达。测试没有人为切断确认报文。

队列提供至少一次投递。若外部写入已经成功，而进程在记录完成状态前退出，同一任务仍可能再次执行。涉及扣款、发信等操作时，业务层要使用稳定幂等键。完成记录的去重期限取决于 `Retention`。死信保存在 Redis，需建立告警与重放流程。Redis Streams 还需根据消费组进度制定保留策略。不同任务在延迟或重试时可能改变处理次序。

## 隔离复测

在仓库根目录执行，使用 Linux x86-64、Go 1.26.12 或 1.27.0、C 编译器、Bash、Python 3、Redis 6.2 及以上版本。RabbitMQ 和 Kafka 使用 [M4-B 的固定运行时](../../../scripts/m4b-rabbit-kafka.sh)，推荐 Debian 13 和 JDK 21。设置 `M4_RABBIT_HOME` 和 `M4_KAFKA_HOME` 可复用已经校验的安装目录。

~~~bash
bash scripts/m12-brokers.sh
~~~

- 仅复测一种驱动时，在命令末尾添加 `redis`、`rabbit` 或 `kafka`。RabbitMQ 和 Kafka 同时复核原有驱动的失败重投与非法消息处理。
- 默认启动临时 Redis，绑定 `127.0.0.1:16379`，核对进程号后执行测试。可用 `HF_M12_REDIS_BIN` 和 `HF_M12_REDIS_LIB` 指定二进制与动态库。若设置 `HF_M12_REDIS_ADDR=127.0.0.1:端口`，脚本借用外部隔离 Redis，不会关闭它。试验使用随机前缀，保留的键需要随试验实例销毁。
- RabbitMQ 使用 14369、15672、25679，Kafka 使用 19092、19093。两个版本应顺序运行。测试只使用单节点和回环网络，未覆盖跨节点故障切换、Redis 数据丢失或集群吞吐。

迁移参考 Hyperf v3.2.9 的[异步队列](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/async-queue.md)、[AMQP](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/amqp.md) 和 [Kafka](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/kafka.md)。M12 的领取凭据是 Go 协调器内部格式，现有 PHP 消费者需要另外约定业务消息格式再接入。
