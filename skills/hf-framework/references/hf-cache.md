# 缓存并发回填与持久化失效

提交后如何避免缓存旧值？Redis 拓扑与会话选 [hf-redis](hf-redis.md)。

Prevent stale HF cache fills and replay durable model invalidations.

## 实施步骤

1. `cache.New(client, namespace)` 隔离环境，键含租户、权限和数据版本。为 `store.Remember` 指定 TTL 和期限，加载器可重复调用。刷新租约与 TTL 分开，`RememberAhead` 可能向其他请求返回尚未过期的旧值。
2. 提交后 `store.Delete` 可撤销旧加载资格。仅回调无法抵御崩溃。先用 `go doc github.com/hyperf/hf/modelcache` 核实包可用。用 `modelcache.NewInvalidations` 建队列并按 `q.Migration(version)` 建表，同事务 `q.Enqueue(ctx, tx, key)`，所有强约束读入口用 `memo.WithInvalidations(q)`。队列与路由使用同一主库池，失效键完全一致。漏登记和并发窗口仍需直读主库。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/cache.Store.Remember`，检查加载回调如何接收取消和报告失败。

## 场景一 · 旧加载器竞争

- 前置 独立 Redis 前缀，用通道阻塞加载器。
- 操作 在 `store.Remember` 读到旧值后先 `store.Set(ctx, key, fresh, ttl)`，再放行并重新 Get。
- 预期 旧加载失去回填资格，可能返回 `cache.ErrLost`，最终值是 fresh。
- 失败与清理 释放阻塞，核对命名空间与时序，只删本次键。

## 场景二 · 删除失败补偿

- 前置 独享模型、已迁移的待处理表及同池路由器。
- 操作 让 forget 失败，提交改名与失效记录，另一会话 `guarded.Find`。恢复删除后运行 `q.Replay(ctx, 100)`。
- 预期 积压期间读取主库且不回填，重放后旧键与对应事件消失，主库检查失败应报错。
- 失败与清理 按事件 ID 与键核对，禁止重做业务写，恢复测试依赖并清理。

## PHP 对照边界

- 部分迁移 · `hyperf/cache`、`hyperf/model-cache`

主线手册 · [缓存与租约](https://github.com/hyperf/hf-docs/blob/main/data/cache.md)
