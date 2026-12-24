# M23 · 缓存、Redis 与可靠队列

[基线 e6f2992](https://github.com/hyperf/hyperf-go/commit/e6f299271e082c20262875eb7e095d332d4eae93) · [上期](../m22/README.md) · [108 组件矩阵](Hyperf_Go_M23_108组件迁移进度.csv) · [API 增量](api-additions.txt)

按 [Beta 清单](../m19/docs/beta.md) 第四组复核 cache、redis、async-queue。其余 105 项沿用上期记录。增加一个公开方法，沿用现有依赖。框架仍为 Alpha，候选版本稳定性与发行验收另行执行。

| 场景 | 可复核断言 |
| --- | --- |
| [缓存刷新](../../src/cache/refresh_test.go) | 两个客户端共用加载资格。刷新期间允许其他读者命中，覆盖或失效后重新填入的值不会被迟到的加载器覆盖。刷新失败时再次检查 Redis，旧值仍有效才允许返回，不延长有效期 |
| [消费者接管](../../src/queue/redisstream/sentinel_test.go) | 在接管前拒绝原消费者过期续租和确认。先确认待处理记录已复制，再让 Sentinel 主动切主。原客户端连接新主库后重新消费，拒绝旧所有者确认，最终待确认数和独占流长度均为零 |
| [双重回执丢失](../../src/queue/reliable/receipt_test.go) | 独立 HTTP 服务将订单写入 MySQL，提交后断开连接。第二次请求使用同一订单号，客户端在解码前丢弃 Redis 完成回复并断连。新消费者重领流消息后不再发起第三次请求。断言两次尝试、一笔账、总额 75、无待确认消息，原客户端重连重投也不重复入账 |

## 复测

在 Go 1.26.12 和 1.27.0 使用[专项脚本](../../scripts/m23-redis.sh)。离线入口在核心检查中重复运行三轮，核对[公开 API](api.txt)。

~~~sh
make redis-boundaries
bash scripts/check.sh
~~~

真实服务入口要求 Linux、Docker、Python 3、一次性 MySQL 8.4 测试库 m3test（回环端口 13306）。脚本用随机口令启动 Redis 8.0 主从与单 Sentinel，使用回环端口 17379、17380 和 27379。缓存、回执测试各跑三轮，切主跑一次，退出时移除容器。缺少测试或跳过用例均会失败。

~~~sh
make redis-boundaries-live
~~~

提交标记 `[m20-live]` 在 [GitHub Actions](https://github.com/hyperf/hyperf-go/actions) 的数据服务和上游对照任务中分别执行一轮完整专项。新增测试检验 Go 行为，未进行 PHP 双端故障对照。

[缓存](../../docs/data/cache.md)采用显式调用和同步刷新。[队列](../../docs/services/queue.md)仍是至少一次投递，业务幂等由下游负责。未验证 Sentinel 多节点选举、网络分区、未复制数据的恢复或其他消息驱动。
