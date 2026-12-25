# M38 · 注册中心与队列容灾

[阶段索引](../README.md) · [研发路线](../ROADMAP.md) · [上期记录](../m37/README.md) · [108 组件矩阵](Hyperf_Go_M38_108组件迁移进度.csv) · [沿用的公开 API](../m37/api.txt)

从已验收的 [0714b463d6e965b4cebd34e6e2189683d83bcd96](https://github.com/hyperf/hyperf-go/commit/0714b463d6e965b4cebd34e6e2189683d83bcd96) 接续。M37 的[功能提交](https://github.com/hyperf/hyperf-go/actions/runs/51756085509)在 RC1 适配器检查失败，随后[修正提交](https://github.com/hyperf/hyperf-go/actions/runs/51757157088)全部选中任务通过。本期沿用 1,371 条声明及字段，核对 270 项类型契约。没有新增依赖。

[矩阵检查](../../scripts/m38-records.py)核对 M37 的全部列和顺序。末四列记录当期判定、范围、直接证据及后续动作。直接验证 service-governance、service-governance-consul、service-governance-nacos、consul、nacos、kafka、nats、amqp、async-queue 的指定路径，99 项沿用上期。分类保持完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。后续目标与退出条件移至独立的[研发路线](../ROADMAP.md)，M35 继续保留复审依据和准入建议。

## 注册组部分失败

[组注册](../../src/discovery/registration.go)原来只撤销收到成功回执的前缀。在隔离的 Consul 1.20.6 和 Nacos 1.4.7 上，第二个实例已写入而调用方丢失回执时，旧实现均遗留一个实例。现有原生客户端为每次组注册添加独立标记，注册前核对占用情况，撤回时按逆序核对归属，涵盖结果不确定的那一项。

- [离线回归](../../src/discovery/group_ownership_test.go)使用 HTTP 替身核对冲突、响应错误、外部替换、取消、拒绝查询、目录满页与截断、回滚错误。另用内存注册表验证逆序释放和组退出。
- [真实中心](../../src/discovery/group_live_test.go)先用独立观察者确认两项均已登记，再在 HTTP 客户端丢弃第二项成功回执并取消父上下文。第三项没有发出，前两项均被撤销。确认清空后重新登记三项，再取消和重复关闭，最终无残留。
- 另以已有注册占住第二项，第一项成功后整组失败。仅撤销第一项，保留原记录。Consul 按代理的服务 ID 核对，Nacos 按服务、集群、IP 和端口核对，不依赖元数据 ID 唯一性。Nacos 的发现列表可能延迟更新，观察者在两秒内轮询确认。另用已禁用的同地址实例核对，保留其原始 ID。

回滚需要中心可达、允许查询且能在独立的三秒预算内清理。所有权查询与删除之间仍需独占实例键。自定义 Registry、跨节点分区和超时后服务端才落地的写入不在无残留保证内。部署限制见[注册组手册](../../docs/services/governance.md)。

## 三种真实换主

使用合成消息，按 ID 对照发布、重投和最终进度。三种代理均从三个副本中终止实际主节点。队列驱动沿用现有实现。

| 组件和测试 | 故障注入与对账 | 旧消费者与最终进度 |
| --- | --- | --- |
| [Kafka 3.9.1](../../src/queue/kafka/rebalance_test.go) | 三节点 KRaft、单分区、最小同步副本数 2。旧处理器持有偏移 0 时终止主节点，确认任期增加、同步副本从 3 变 2。换主前后各发布两个 ID，新成员逐条核对键、载荷和偏移 0–3 | 经典 Range 消费组完成分区交接。新成员提交到 4 后，旧处理器才返回成功，收到 ErrRevoked。前后两次读取组偏移均为 4，日志末端为 4 |
| [NATS 2.11.8 JetStream](../../src/queue/nats/failover_test.go) | 三份文件存储副本和持久消费者。A 已确认、B 在途时终止流主节点，换主后发布 D。存储顺序为 A B C D，投递为 A B B C D | 保持旧连接，观察到 B 首次投递的迟到 ACK。前后 AckFloor 的流序号均为 4、消费序号均为 5，未投递和待确认数均为 0 |
| [RabbitMQ 4.1 与 MySQL 8.4](../../src/queue/rabbit/failover_test.go) | 三节点仲裁队列，第二笔入账后、确认前终止主节点。切换前四笔、切换后一笔，逐 ID 核对 11、23、37、49、53 五个金额。第二笔投递两次，五个 ID 的回执均完成，各写一次 | 新消费者确认后，旧通道迟到 ACK 失败。核对新主和旧节点重新加入后的队列状态，就绪、待确认和活跃消费者数均为 0 |

Kafka 和 NATS 验证代理进度，未执行外部扣款。RabbitMQ 依靠同一个 MySQL 事务写入业务和收件回执。未覆盖失去多数节点、跨机房或外部副作用恰好一次。NSQ 的节点发现不提供复制选主，未将其单节点恢复算作集群换主。

## 复测与验收

在 Linux/amd64 完整检出目录，分别将 Go 1.26.12、1.27.0、1.28rc1 加入 PATH 首位。需要 C 编译器、Python 3、Java 21、本机 Docker 和下载测试依赖的网络。只使用隔离实例与合成数据。注册中心复用既有下载校验脚本和随机回环端口。Kafka 使用内部网络，NATS 使用禁用外网的容器。RabbitMQ 使用独立容器网络，回环端口 18561–18563 和 13306 必须空闲。

~~~bash
python3 scripts/m38-records.py
bash scripts/m38-registry.sh core
bash scripts/m30-brokers.sh core
bash scripts/m38-registry.sh live
bash scripts/m38-kafka.sh
bash scripts/m38-nats.sh
bash scripts/m38-rabbit.sh
bash scripts/check.sh
~~~

按矩阵中 8 个不同测试名核对通过事件。离线 TestGroupRollback 和 TestM38GroupOwnership 各三轮，另检查 TestDeliveryFence。真实服务的两项注册和三项换主各一轮。跳过、取消或缺项不得计为通过。全仓回归另覆盖工作区、核心、竞态、适配器、归档、生成应用和本地安装。

[CI](../../.github/workflows/ci.yml)使用 `[m38-live] [m35-live] [m20-live]`，按最终提交核对三个版本的常规任务和本期专项，以及单节点回归、注册发现、归档、数据服务、GTID 和 PHP 对照。PHP 参照沿用 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，归档 SHA-256 为 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。核对 108 个包的入口声明与[验证器](../../src/validation/relations_test.go)的 42 组输入，预期 37 组一致，保留数字字符串、数值布尔、条件字段类型、空值及空白字符串的五项差异。未在 PHP 端重建故障拓扑，不据此推断全量等价或稳定版准入。
