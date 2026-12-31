# 进程内 LRU、Redis 回填与持久化失效

提交后如何避免缓存旧值？Redis 拓扑与会话选 [hf-redis](hf-redis.md)。

Prevent stale HF cache fills and replay durable model invalidations.

## 实施步骤

1. `cache.New(client, namespace)` 隔离环境，键含租户、权限和数据版本。为 `store.Remember` 指定 TTL 和期限，加载器可重复调用。刷新租约与 TTL 分开，`RememberAhead` 可能向其他请求返回尚未过期的旧值。
2. 提交后 `store.Delete` 可撤销旧加载资格。仅回调无法抵御崩溃。先用 `go doc github.com/hyperf/hf/modelcache` 核实完整模块提供顶层包。加载函数可直接执行 SQL。用 ORM 时，在 `orm.Options.AfterCommit` 回调中返回 `memo.Forget(ctx, id(v))`，其中 `id` 提取模型主键。需要持久化失效时，用 `modelcache.NewInvalidations` 建队列并按 `q.Migration(version)` 建表，同事务 `q.Enqueue(ctx, tx, key)`，所有强约束读入口用 `memo.WithInvalidations(q)`。队列与路由使用同一主库池，失效键完全一致。漏登记和并发窗口仍需直读主库。
3. 需要单进程缓存时，导入 `github.com/hyperf/hf/cache/lru`，调用 `lru.New(capacity, ttl)` 得到 `*lru.Cache`，两个参数必须为正。按条目数淘汰，命中只更新 LRU 顺序，重新写入才重置 TTL。`Set` 和 `Get` 复制字节切片，按 `hit` 区分空值和未命中。实例由进程复用，跨进程失效需另行处理。

积压量大时，对照 `WithInvalidations` 查询的实际计划，再决定是否用 `q.CacheKeyIndexMigration(version, schema)` 追加非唯一索引。用新版本保留建表历史，MySQL 传空模式名，PostgreSQL 传实际模式名。预留锁等待和磁盘预算，回退只移除新增索引。

新建项目用 `--with cache-store` 可直接注入 `*cache.Store`。在隔离 Redis 上用唯一前缀验证写入、命中、删除和未命中。用 `go list -deps .` 核对不含商品示例、ORM 和 MySQL 驱动。需要商品示例再选 `cache`。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/cache.Store.Remember`，检查加载回调如何接收取消和报告失败。

在单进程用 `lru.New(2, 10*time.Second)`，从第 0 秒写 A、B，第 5 秒读 A，第 6 秒写 C。此时 B 应被淘汰，第 10 秒 A 过期、C 仍命中。可用 Go 的 `testing/synctest` 控制时间，无需 Redis。

按手册“用切面缓存只读标题”对照显式调用和绑定了 `aop.Require` 的只读函数。两者共用含租户、商品编号的键和相同 TTL。让多个读取同时未命中，核对只加载一次。空标题可命中，错误和取消后的迟到结果不回填，提交后失效再读应得到新标题。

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
