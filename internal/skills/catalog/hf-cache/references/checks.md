# 缓存并发回填与持久化失效的验证

在目标版本运行 `go doc github.com/hyperf/hf/cache.Store.Remember`，检查加载回调如何接收取消和报告失败。

在单进程用 `cache.NewLocal(2, 10*time.Second)`，从第 0 秒写 A、B，第 5 秒读 A，第 6 秒写 C。此时 B 应被淘汰，第 10 秒 A 过期、C 仍命中。可用 Go 的 `testing/synctest` 控制时间，无需 Redis。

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
