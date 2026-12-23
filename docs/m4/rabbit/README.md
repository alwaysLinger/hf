# M4 · Hyperf AMQP 与 Go 的 RabbitMQ 互通

## 结论

实测的订单事件可以双向传递。发送端收到 RabbitMQ 的确认，只能确定代理已处理发布操作。本轮两个未路由的事件均获发布确认，但没有进入任何队列。建议将路由结果纳入出站记录更新条件，消费者独立检查事件去重。

单节点 RabbitMQ 4.0.5，Erlang 27.3.4.1，Linux amd64。PHP 8.4.27、Swoole 6.3.2、Hyperf 3.2.9 与 php-amqplib 3.8.0。Go 1.26.12 与 1.27.0 使用 amqp091-go v1.10.0，分别运行 `go vet` 和竞态检测构建，均从真实 PHP 进程与真实消息代理采集。两个版本 [主记录](../../../plans/m4/rabbit/evidence/cases.json) 和 [复测记录](../../../plans/m4/rabbit/evidence/go127/cases.json) 逐字节一致。15 项断言包含已知差异，重复执行不累计。

| 场景 | 数量 | 实际观察 |
| --- | ---: | --- |
| 双向传递 | 2 | PHP 发 Go 收、Go 发 PHP 收均可确认并消费。大整数订单号、精确金额以字符串传递。保留 null 与中文 |
| 空对象形状 | 1 | Go 发布的 `extra:{}` 仍以对象存在于原始消息。Hyperf 默认 JsonPacker 关联数组解码后再编码变为 `extra:[]` |
| 重入队 | 3 | PHP NACK 默认重入队、PHP REQUEUE、Go Nack(requeue=true)，随后由另一端收到同一事件且 redelivered=true |
| 死信 | 3 | PHP 显式禁用重入队后 NACK、PHP 处理器抛异常及 Go Reject(false) 的消息均进入死信队列。首个死因是 rejected |
| 消费者异常终止 | 2 | 两种消费者分别在取到消息、确认前被父进程 SIGKILL，退出码 -9。另一端读取相同事件，redelivered=true |
| 不可路由 | 2 | 无绑定键 missing。Hyperf 发布确认返回 true。Go 启用 mandatory 后收到了 312 NO_ROUTE 和正向确认。两次核查主队列、死信队列均为空 |
| 单个读取者重入队 | 1 | 入队版本 14、15、16，首次读取 14 并重入队，观察到读取序列 14、14、15、16。没有测试并发消费者的全局顺序 |
| 单节点重启 | 1 | PHP 发布并确认持久化消息。父进程正常终止 RabbitMQ，沿用临时数据目录重启。主队列仍有 1 条，Go 读取原始事件并 ACK |

共 17 次发布均获得肯定确认。涉及 3 条死信、2 次消费者强制终止和 1 次代理正常重启。未覆盖多副本、集群网络分区、磁盘损坏、代理断电恢复、重复业务副作用去重或生产负荷。消费前中断与确认丢失后的业务去重需要区分，此处只检查 AMQP 交付和协议结果。

## 实现选择

- 发送侧实际执行 `Hyperf\Amqp\Producer::produce($msg, true, 5)`，通过 ConfigProvider 注册的默认 JsonPacker 编码。AMQP 属性 `content_type=text/plain`、`delivery_mode=2`。Go 发送 `application/json`、持久化模式及与事件号相同的 MessageId。两侧都能按约定解析本次 JSON，桥接器需要同时接受上述两种类型。若业务区分空对象和空数组，建议保留原始字节或显式指定对象解码器。
- PHP 消费侧显式启动处理循环，实际执行 `Consumer::consume`、`ConsumerMessage`、ConnectionFactory、SwooleIO 与 Hyperf 的异常处置逻辑。单次进程最多消费一条，预取为 1。PHP 异常被组件捕获后按 DROP 处理。本次有死信绑定，因此死亡消息可查。需要重试的异常应设计明确的重试路径及上限。
- 主交换机 `hf4.topic`，路由键 `order.changed`，持久化队列 `hf4.main`。为本次测试显式设置队列死信参数，替代 QueueBuilder 的默认参数。死信交换机 `hf4.dlx` 将键 `dead` 路由到队列 `hf4.dead`。Go 读取采用手动确认的 Basic.Get，PHP 使用 Basic.Consume。未比较预取吞吐、自动发现或完整进程托管。
- 只有测试数据。实验的消息字段为 v、event_id、type、order_id、version、tenant、amount、note 和可选的 extra。Go 端允许 v=1、type=order.changed，要求非空事件号及订单号。探针只处理约定字段，不实现未知字段透传。对不可路由事件，业务系统应将 mandatory 退回与确认回调关联，收到退回时记录发布失败并排查绑定。发布确认和消费确认分别记录。

## 复测

使用 Debian 13 x86-64 普通账户，准备 Bash、curl、dpkg-deb、Python 3.10+、Go 与 C 编译器，以及根目录说明中已安装的 HYPERF_PHP_HOME。首次安装依赖 Debian、Composer 和 Go 模块下载。不要使用已有数据目录，使用独立测试环境的回环网络。下面从本目录执行。

~~~bash
export M4_RABBIT_HOME="$(mktemp -d)/runtime"
bash setup.sh
bash run.sh "$M4_RABBIT_HOME/results"
~~~

`setup.sh` 只会向指定的新目录解包依赖，使用 packages.sha256、composer.lock 和 go.sum 锁定版本。`run.sh` 检查 50 份 AMQP 核心来源和 ProcessManager、JsonPacker 的源码摘要，使用新建的临时目录、独立账户口令和回环端口 15672（本实验的 AMQP 端口）、14369（epmd）及 25679（Erlang 分布式通信）。程序结束时停止自己启动的服务并清理临时数据。保存的结果无测试口令。使用其他目录重跑，无须重新下载依赖。

### 复用消息代理

`python3 lab.py COMMAND ...` 会拉起单个临时 RabbitMQ，将随机密码通过 M4_RABBIT_PASSWORD 传递给子命令，固定用户 hf4。所有需要操作同一代理的命令必须在同一个子命令内完成。代理退出后删除的只有临时实例数据。若手动调用 PHP 消费器，关闭标准输入或传入空 JSON。

~~~bash
go build -o "$M4_RABBIT_HOME/client" .
python3 lab.py bash -euc '
  c="$M4_RABBIT_HOME/client"
  "$c" init -
  echo "{\"v\":1,\"event_id\":\"e1\",\"type\":\"order.changed\",\"order_id\":\"9007199254740993\",\"version\":1,\"tenant\":\"cn\",\"amount\":\"12.3400\",\"note\":null}" | "$c" publish -
  "$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off reference.php consume ack </dev/null
  "$c" status -
'
~~~

## 依据

[Hyperf 中文文档](https://hyperf.wiki/3.1/#/zh-cn/amqp) · [Producer](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/amqp/src/Producer.php) · [Consumer](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/amqp/src/Consumer.php) · [RabbitMQ 确认语义](https://www.rabbitmq.com/docs/confirms) · [死信交换机](https://www.rabbitmq.com/docs/dlx)。本轮对照的 3.1 路径中文正文与锁定版本的 docs/zh-cn/amqp.md 逐字节一致。
