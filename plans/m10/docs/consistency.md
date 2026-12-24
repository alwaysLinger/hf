# M10-D/E · 主从延迟与缓存失效恢复

[读写路由](../../../src/database/position.go) · [真实主从测试](../../../src/database/replica_test.go) · [失效记录](../../../src/modelcache/invalidations.go) · [进程中断实验](../../../src/modelcache/invalidations_test.go)

## 跨请求读取已提交的数据

同一个 `database.Session` 在事务内走当前事务，提交后或结果未知时保持读主库。新建的普通会话依然可能读到落后的副本。对于必须读到已确认提交的后续操作，在主库提交后获取一个 `MySQLPosition`，将它交给同进程、同一 `Router` 的后续会话。

~~~go
// 前一个操作已确认提交。失败时只处理读取路径，不重放前一个写入。
pos, err := router.MySQLPosition(ctx)
if err != nil {
    return err
}
next, err := router.SessionAfterMySQL(ctx, pos)
if err != nil {
    return err
}
row, err := model.Find(ctx, next.Reader(), id)
if err != nil {
    return err
}
fmt.Println(row)
~~~

一次采样读取主库已执行的全局 GTID 集合。它可能包含其他事务，因此有时会更保守地读主库。新会话选定一个读池，通过 `GTID_SUBSET` 检查该副本是否覆盖要求的集合。

| 观察 | 行为 |
| --- | --- |
| 已追平 | 本次会话用选定读池，之后如有写入仍遵循写后读主库规则 |
| 尚未追平或读池 GTID 未启用 | 该会话选主库，新会话可再次判断 |
| 无读池 | 使用主库 |
| 主库未启用 GTID、位置为空、Router 不同、检查出错或请求取消 | 返回错误，调用方可根据剩余时限显式读主库或失败退出 |

带位置的会话会绕过共享模型缓存。`modelcache.Find` 通过已核对的 `Reader()` 加载，不回填 Redis。普通缓存未命中时仍然只从主库回填。位置检查不等待复制，也不自动重试写入。测试里的 `WAIT_FOR_EXECUTED_GTID_SET` 只用于确认测试副本追平。

要求每个池固定连接同一个实例，读写处在无复制过滤的同一拓扑。位置仅在同一个 Router 实例内传递，不支持跨进程序列化。拓扑变化、代理随机切换后端、故障转移、数据修复或 GTID 被重置后需要重新建立路由。此测试没有测量真实流量下的延迟分布。参考 [MySQL GTID 函数](https://dev.mysql.com/doc/refman/8.4/en/gtid-functions.html)。

## SQL 提交和 Redis 删除间的故障窗口

失效表与商品表使用同一 MySQL 主库和同一事务。一个失效表只服务一个缓存命名空间。每条事件有独立 ID，即使商品相同也不合并确认。失效回调必须允许重复执行。

~~~go
queue, err := modelcache.NewInvalidations(pool, "product_invalidations", memo.Forget)
if err != nil {
    return err
}
// 部署时将 queue.Migration(version) 加入迁移计划。此处假定已建表。
// memo 的键类型为 string，模型不要再重复注册 memo.AfterCommit。
out := session.Within(ctx, func(tx *data.Scope) error {
    if err := model.UpdateDirty(ctx, tx, original, edited); err != nil {
        return err
    }
    return queue.Enqueue(ctx, tx, edited.ID)
})
~~~

- 业务写入或 `Enqueue` 出错时，把错误返回给外层事务。回滚和保存点撤销不会留下相应的任务。
- 提交后立即尝试删除 Redis 值及正在回填的租约。删除成功才按事件 ID 确认。提交后进程退出、删除失败、确认失败都会保留可重试的工作。确认成功但响应丢失时也可能已经没有待办。
- `out.State == data.Committed` 且有错误时，先处理回调失败。`Unknown` 时先查主库核对结果。两种情况下都不要盲目重放业务写入。
- `queue.Replay(ctx, limit)` 接受 1 到 1000，按待处理时间和事件 ID 选取一批，释放 SQL 连接后再做 Redis 操作。失败的记录更新尝试次数和下次排队次序。单个回调错误或 panic 不阻止其他事件。返回值统计当前消费者实际确认的行数。多个消费者可以重复删除，只有一个能确认同一事件。

在商品示例中执行 `shop product-cache-repair` 会处理一批待办。重复运行直到确认积压清空，持续失败时记录告警并退避，避免紧密轮询。可在主库检查下列指标。

~~~sql
SELECT COUNT(*) AS pending, MAX(attempts) AS max_attempts
FROM shop_product_invalidations
~~~

写入前仍需拿到 Redis 租约，Redis 在该步骤不可用时命令会直接失败。商品命令即使收到相同标题也会安排一次失效，模型自身不发送无变化的 UPDATE。无人执行回放时，故障后的缓存可能在 TTL 内继续提供旧值。要求强制读取主库时使用 `model.Find(ctx, session.Primary(), id)`。这是提交后补偿机制，不保证跨存储原子性或恰好一次删除。
