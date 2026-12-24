# M9-E · 连接池、读写路由与模型缓存

[商品接入](../../../src/modules/products/products.go) · [双池与 Redis 实测](../../../src/modelcache/model_test.go) · [事务结果](../../../src/data/tx.go)

## 一个请求创建一个 Session

由应用打开、探活和关闭 `*sql.DB`。`database.ConfigurePool` 会先验证上限，再应用连接数、最长寿命和最长空闲时间。`MaxOpen` 至少为 1，`MaxIdle` 不能超过它。超时和寿命取 0 表示不按该项过期。调用方应给请求设置截止时间，避免连接池耗尽时无限等待。

~~~go
if err := database.ConfigurePool(writer, database.PoolOptions{
    MaxOpen: 20, MaxIdle: 5,
    Lifetime: 30 * time.Minute, IdleTimeout: 5 * time.Minute,
}); err != nil {
    return err
}
router, err := database.NewRouter(writer, readerA, readerB)
if err != nil {
    return err
}
session := router.Session()
~~~

复用 `Router`，每个请求重新获得 `Session`。后者仅供单个 goroutine 顺序使用，不能跨请求存储或并发共享。对各读池分别设置上限。没有读池时使用主库。传递读取对象时就近调用 `session.Reader()`，不要在事务外提前保存它。

| 时点 | Reader | 模型缓存 |
| --- | --- | --- |
| 首次普通读 | 在各请求间轮询，单个请求固定一个读池 | 命中直接返回，未命中只向主库加载 |
| `session.Within` 内 | 同一主库事务 | 直接查询该事务，不回填 |
| 已提交或结果未知 | 本请求余下时间走主库 | 绕过 Redis |
| 已回滚或未开始 | 恢复进入事务前的选择 | 恢复此前的绕过状态 |

## 接入模型缓存

用 `cache.New` 按应用、租户、表和可见性分配独立命名空间。再调用 `modelcache.New(store, ttl, identify, key)`，其中 `identify` 从模型提取主键，`key` 将主键唯一映射为字符串。将 `memo.AfterCommit` 传给 `orm.Options.AfterCommit`，读取时使用 `memo.Find(ctx, session, id, model.Find)`。命中时不会再调用加载函数，授权检查应放在读取前。只缓存可无损 JSON 往返的投影，不能让普通读和 `WithDeleted` 共享缓存。命中错误主键会返回 `modelcache.ErrIdentity`。

写入统一放在 `session.Within(ctx, func(tx *data.Scope) error { ... })`。直接操作其他连接、绕开模型或使用原生 SQL 会绕过自动失效和写后路由，需要自行处理。回滚的保存点会丢弃内部回调。提交成功后各回调按照注册次序共享三秒的上下文预算，前序错误或 panic 会被收集，后续失效仍会尝试执行。超时需要回调主动响应。

- `Committed` 同时带错误时，数据库已提交。记录失败的主键，重试 `memo.Forget(ctx, id)` 或执行应用级补偿，切勿重放整笔写入。
- `Unknown` 代表无法确定最终写入状态，回调没有执行。使用业务幂等键和主库记录核实结果，处理缓存。新请求仍可能读到旧值。
- SQL 和 Redis 没有分布式原子提交。提交与失效之间、进程中断或 Redis 不可用时都可能留下旧值。要求严格新鲜度时，直接使用 `model.Find(ctx, session.Primary(), id)`。商品示例设置一分钟缓存，未内建持久补偿队列。

同实例双池只能验证路由、连接等待、事务可见性和失效行为。真实复制延迟、主从切换及 Redis 集群故障仍需独立测试。
