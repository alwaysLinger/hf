# Kafka · 双向迁移与故障复测

**可以在旧消费者退出且原组为空后接续消费。当前配置禁止直接假定两端可以同时加入同组。** 两个语言的客户端在未约定生产分区规则时，同一订单可能转移到另一分区。任何依赖分区内顺序的切换都应先核对这一点。

## 实测范围

- Apache Kafka 3.9.1，单进程 KRaft，单副本 broker 与 controller 只监听 127.0.0.1:19092、19093。Java 21、Swoole 6.3.2、PHP 8.4.27。Go 1.26.12 和 1.27.0 各独立起一套新实例。生产端等待全部同步副本确认，本机只有 1 个副本。
- PHP 加载 Hyperf v3.2.9 的 Kafka Producer、ConsumerManager、AbstractProcess 与默认配置，使用 longlang/phpkafka v1.2.5。控制器直接调用 ConsumerManager 生成的进程对象的 handle 方法，运行真实消费者与事件分派。明确使用手动 ACK，间隔和会话时长为实验调整过的短值。未验证完整服务启动时的注解发现和多进程管理。
- Go 使用 franz-go v1.19.5、kadm v1.16.1，禁用消费端自动提交，单条 CommitRecords，显式选择 range 消费组分配器。两端读取相同协议的 JSON，订单号与金额采用十进制字符串。速度和高可用性不在本实验范围内。
- `evidence` 与 `evidence-go127` 含真实返回数据。两版使用同一输入，以下计数只记一次。Python 校验器独立检查原始事件与位点。

## 结果及决策

| 验证 | 观察 | 证据 |
| --- | --- | --- |
| 跨语言收发 | 两方向各 6 条，显式指定两个分区，每分区内版本 1、2、3 有序，最终已提交位点均为 3。校验 key、类型、空对象、NULL、中文与金额 | interop.json |
| 分区选择 | 4 分区、24 个连续大整数的十进制字符串作为 key。原生算法有 19 个落点不同。使用与 64 位 PHP 相同的 CRC32 取模后，实际重新投递并读取，24 个落点全部一致 | routing.json |
| 混合组 | Hyperf 消费者存活时，Broker 返回的协议名是 group。实验用 Go 发送仅声明 range 的正常 JoinGroup 请求，Broker 拒绝并返回 23 INCONSISTENT_GROUP_PROTOCOL | crash.json |
| 中断恢复 | 第 1 条已提交，第 2 条写入实验控制器的 SQLite 记录后阻塞 ACK，向该消费者发 SIGKILL。等待组变为 Empty，由另一语言接手相同组。两个方向都读回第 2、3 条，提交位点 1 → 3 | crash.json |
| 幂等对照 | SQLite 独立文件保存模拟的处理结果，event_id 为主键。中断前写入版本 1、2，再次打开后重放两条，新增行数为 0、1，最终只有 1、2、3。由测试控制器执行该模拟，不等同于实际业务写入与 Kafka 的原子提交 | crash.json |
| 手动 REQUEUE | 在空组中先投一条，PHP 返回一次 REQUEUE 后正常退组。Broker 仍无已提交位点。Go 接手后取得相同 event_id 的两条记录，offset 分别为 0、1。该路径会重新发布事件，应有去重和重试上限 | requeue.json |
| 组内重平衡 | 两个 Go 消费者经历 1 → 2 → 1。两分区最初归 A，B 加入后各持一个，B 被 SIGKILL 后 A 重新接管两个分区。两轮由 PHP 生产，最终两个已提交位点均为 2 | balance.json |

落点比例只描述这 24 个键。Go 的 aligned 模式只适配非空键，未模拟 PHP 空键随机起点的轮询。不同客户端的分配策略类名相似也不能证明组协议名兼容。若消息需要保序，切换时固定 key 字节与分区数，逐分区确认提交位点，再启动新的消费者。处理端应允许重复投递，按业务唯一键去重。未覆盖多副本复制、leader 切换、跨集群迁移、压缩批次、SASL、TLS 或 Kafka 事务。

## 复测

先按总包说明准备 `HYPERF_PHP_HOME`。需要 Linux x86-64、JDK 21、Python 3.10+ 含 sqlite3、Bash、curl、tar、sha512sum、sha256sum、Go 1.26+ 和支持竞态检测的 C 编译器。首次安装联网获取 Apache 官方归档、Composer 锁定依赖与 Go 模块，预留约 1 GiB 磁盘空间。Composer 安装时对 longlang/phpkafka 和 google/crc32 显示 abandoned 提示。这里保留上游兼容版本用于验证。

~~~bash
export M4_KAFKA_HOME="$(mktemp -d)/runtime"
bash setup.sh
bash run.sh /tmp/m4-kafka-new
python3 audit.py evidence
python3 audit.py evidence-go127
~~~

`run.sh` 每次创建新临时日志与数据目录，主动检查端口可用性，关闭自己启动的 broker 并清除临时数据。若网络隔离按命令划分，应使用同一 shell 调用脚本。`audit.py` 仅复查存档。`broker.sh` 启动与关闭 broker，可把独立客户端测试命令作为参数。未在源码包中附带 Kafka、JRE 或 PHP 二进制。

[Kafka 官方归档](https://archive.apache.org/dist/kafka/3.9.1/) · [Hyperf 在线文档](https://hyperf.wiki/3.1/#/zh-cn/kafka) · [ConsumerManager](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/kafka/src/ConsumerManager.php) · [phpkafka 分区选择](https://github.com/swoole/phpkafka/blob/f42bfa7c97b1f2c751e2a956e597b970407faad1/src/Producer/Partitioner/DefaultPartitioner.php) · [Go 客户端](https://github.com/twmb/franz-go/tree/v1.19.5/pkg/kgo)
