# M4-B 消息驱动 · RabbitMQ 与 Kafka

两个驱动都在主模块，应用可直接导入 [rabbit](../../src/queue/rabbit/rabbit.go) 或 [kafka](../../src/queue/kafka/kafka.go)。两者实现 [queue.Driver](../../src/queue/queue.go)，使用包含 `id`、`name`、`payload` 的 JSON，显式重放时额外传递 `generation`。沿用 M4 的客户端与分区规则。之前 PHP 探针使用的 `order.changed` 原始消息需要转换为当前信封，建议切换到专用队列或主题。

## 接入与关闭

应用组装时选择其一。RabbitMQ URL 从外部配置传入。Kafka 主题需要预先建立，只有消费端要求设置组名。

~~~go
rabbitDriver, err := rabbit.New(rabbit.Config{
    URL: os.Getenv("AMQP_URL"), Queue: "orders",
})
~~~

~~~go
kafkaDriver, err := kafka.New(kafka.Config{
    Brokers: []string{"127.0.0.1:19092"}, Topic: "orders", Group: "projector",
})
~~~

检查构造错误后，把实例作为 `queue.Driver` 交给调用方。`driver.Publish(ctx, message)` 同步等待确认。`worker.Run(ctx, driver)` 持续消费，单实例只允许一个消费循环。正常停机时先取消上下文，等待消费循环和在途发布返回，再调用 `driver.Close()`。处理函数应响应取消。驱动不会自行重启退出的消费循环。

| 条件 | RabbitMQ | Kafka |
| --- | --- | --- |
| 发布成功 | 声明持久队列，每次发布使用独立通道，持久消息、mandatory、publisher confirm，并检查退回通知。未路由返回 `rabbit.ErrUnroutable` | 同步等待全部 ISR 确认。默认以消息 ID 做 key，可用 `Config.Key` 提供非空的稳定业务键 |
| 处理成功 | prefetch 为 1，只 ACK 本条 | 禁用自动提交，每次最多取一条。处理与提交期间延后再均衡。成功后用独立 5 秒上下文提交下一位点 |
| 处理报错或信封非法 | NACK 并重新入队，返回错误 | 保持已提交位点，退出该消费组会话。再次调用 Consume 建立新会话，丢弃旧预取缓存 |
| 应用重试与死信 | 由 [Worker](../../src/queue/worker.go) 控制 | 同左 |

无法解码的信封不会进入 Worker。需在运维流程中检查和隔离坏消息，否则可能反复阻塞消费。处理成功到确认之间发生断连可能引发重投，接收方需按消息 ID 幂等。发送超时可能发生在服务端已接收之后。RabbitMQ 客户端 v1.10.0 的底层写入和部分通道操作不直接响应上下文取消，确认等待可取消，网络中断场景仍受连接超时约束。

RabbitMQ 默认以队列名经默认交换机路由。显式交换机和绑定由应用预配，mandatory 只能证明存在可用路由。Kafka 使用经典消费组协议与 range 分配策略。旧 PHP 组的协议名可能不同，[M4 实测](../m4/kafka/README.md)出现过错误 23，切换前要检查原组已退出。跨事件的订单保序需要显式按订单 ID 分区，并保持分区数量与 key 字节不变。默认事件 ID 只保证相同 key 的分区选择相同。

## 实测和复跑

使用本机隔离的 RabbitMQ 4.0.5 与 Apache Kafka 3.9.1 单节点 KRaft。两种语言之间的互通证据仍以 M4 为准。本轮直接验证 Go 驱动与真实 broker 的交互。

| 验证 | 观测 |
| --- | --- |
| RabbitMQ 路由与重投 | 缺失路由返回 312。发布两条后 ready 为 2，第二条处理失败后为 1，同一驱动重启消费后为 0。非法信封保留 1 条 |
| Kafka 分区与位点 | 四分区，键 `9007199254740993` 经 CRC32 取模落在分区 3。第二条处理失败时组位点 1，重新处理成功后为 2，遇到非法信封仍为 2 |
| 处理次序 | 两端处理器均收到 `v1、v2、v2`，重投时成功返回并取消上下文，消费循环正常退出 |

[Go 1.26.12 结果](../../plans/m4-b/brokers-go126.txt) · [Go 1.27.0 结果](../../plans/m4-b/brokers-go127.txt) · [复跑脚本](../../scripts/m4b-rabbit-kafka.sh)

在仓库根目录运行。本地验证环境为 Debian 13 x86-64、JDK 21、Python 3、Bash、Go 1.26+ 和支持竞态检测的 C 编译器。锁定的 Erlang 动态库依赖 `OPENSSL_3.4.0` 符号，建议使用 Debian 13。提交说明带有 `[broker-live]` 或手动触发 [CI](../../.github/workflows/ci.yml) 时，RabbitMQ 与 Kafka 任务在 Ubuntu runner 上的 Debian 13 容器内执行。脚本自动下载校验并解包两套 broker，依赖 curl、dpkg-deb、tar、sha512sum。复用本地 M4 运行目录时，提前导出绝对路径 `M4_RABBIT_HOME` 与 `M4_KAFKA_HOME`，即可跳过对应下载。测试账号在运行时随机生成，无需 PHP。

~~~bash
bash scripts/m4b-rabbit-kafka.sh
~~~

脚本运行 `go vet` 与 `go test -race`，创建临时 broker 数据目录并在退出时关闭本次启动的进程。RabbitMQ 使用 14369、15672、25679，Kafka 使用 19092、19093，均绑定回环地址。普通 `go test` 只运行离线用例。未覆盖集群故障切换、消息副本丢失、TLS、SASL 或吞吐性能。
