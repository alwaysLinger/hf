# M30 · 消息中间件

[上期](../m29/README.md) · [基线 25400b9](https://github.com/hyperf/hyperf-go/commit/25400b9d53502bb4acf38538ed7607651f6e54c1) · [108 组件矩阵](Hyperf_Go_M30_108组件迁移进度.csv) · [API 快照](api.txt) · [新增声明](api-additions.txt) · [开发手册](../../docs/services/brokers.md)

本轮专项覆盖 kafka、nats 和 nsq。其余 105 行沿用上期。新增 5 项公开声明，不新增 Go 模块依赖。保留原消费入口，发版独立执行。

| 场景 | 验收条件 |
| --- | --- |
| Kafka 3.9.1 | 同组第二个成员接管唯一分区，重读偏移 0、1 并提交到 2。旧处理器在撤销后迟到返回成功，消费调用返回 ErrRevoked，组偏移仍为 2。另测处理失败、重启和错误编码 |
| NATS 2.11.8 | 两个 JetStream 推送订阅实例分摊两个匹配主题的 64 条消息。过滤范围之外的消息不投递，停掉一个实例后另一实例收到第 65 条，待确认数为零。复跑精确拉取与重投 |
| NSQ 1.3.0 | 一个 lookupd、两个 nsqd，登记数依次为 1、2、1、2。保持同一个消费调用，先后从不同节点处理四条消息，每次等待完成确认。复跑单节点失败重排 |

## 复测

在仓库根目录使用 Go 1.26.12 和 1.27.0 分别运行。核心测试需要已下载的模块。实测使用 Linux x86_64、Docker、curl、Python 3 和校验过的 NSQ 归档。需要空闲的回环端口 19092、14222、14150、14151、14160、14161、15150、15151。退出时清理本轮容器、子进程和临时文件。

~~~bash
make broker-check
make broker-live
bash scripts/check.sh
~~~

提交标记 `[m30-live]` 触发双版本专项。每个版本要求 6 个离线测试和 6 个联测逐项通过，另检查格式、API 快照与基线类型兼容性。结果以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 为准。

Kafka 仅覆盖单 Broker 的经典 Range 组。NATS 仅覆盖单节点 JetStream。NSQ 验证消费发现，发布仍固定连接指定节点。未验证跨机房容灾、集群选主或外部业务副作用的恰好一次执行。
