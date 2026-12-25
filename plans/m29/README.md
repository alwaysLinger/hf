# M29 · 消息队列可靠性

[上期](../m28/README.md) · [基线 ea67bb5](https://github.com/hyperf/hyperf-go/commit/ea67bb56f7c151ffda62baca4a994cbde5fb4907) · [108 组件矩阵](Hyperf_Go_M29_108组件迁移进度.csv) · [API 快照](api.txt) · [新增声明](api-additions.txt) · [开发手册](../../docs/services/queue.md)

专项验证 async-queue 和 amqp，另 106 行沿用上期。新增 5 个公开声明，无新增模块依赖。发版单独执行。

| 场景 | 验收条件 |
| --- | --- |
| MySQL 收件回执 | 失败回滚后并发提交 32 份相同消息，同订阅者只写一次。跨代次复用回执，同 ID 不同内容拒绝，另一订阅者独立提交 |
| Redis 调度 | 下游等待提示不缩短原退避。更换消费者后保留等待时间，耗尽 3 次转死信，延迟重放后旧票据和旧代次无效 |
| RabbitMQ 原生死信 | 错误编码和永久失败保留原始内容与拒绝头，普通错误可重投，正常消息可继续确认 |
| 确认前断线 | MySQL 提交后、AMQP 确认前关闭连接，新连接收到重投，累计只入账 75，源队列清空 |
| 故障回归 | 复跑进程异常退出、HTTP 和 Redis 回复丢失、重领、并发投递及未路由退回 |

## 复测

在仓库根目录用 Go 1.26.12 和 1.27.0 分别执行。离线测试依赖已下载的 Go 模块。联测脚本使用 Docker 临时启动 RabbitMQ 4.1、Redis 8.0 和 MySQL 8.4，绑定本机 15672、16379、17379、13306 端口。端口冲突时停止，退出时清理本次容器。

~~~bash
make queue-check
make queue-live
bash scripts/check.sh
~~~

`[m29-live]` 触发双版本专项，要求 6 个离线测试及 10 个联测逐项通过，并检查格式、公开 API 和基线类型兼容性。以相应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 日志为准。

Redis 延迟调度用真实存储和受控票据驱动验证，崩溃恢复使用真实 Redis Streams。原生死信与断线重投使用单节点 RabbitMQ。事务回执只覆盖同库 SQL，不能保证外部副作用只执行一次。未验证集群失去多数节点、死信目标不可用时的可靠投递或 Kafka 再均衡。
