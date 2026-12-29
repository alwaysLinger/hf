---
name: hf-cache
description: 仅适用于 Go 框架 HF。进程内 LRU 缓存。提交后如何避免缓存旧值？Prevent stale HF cache fills and replay durable model invalidations. Redis 拓扑与会话选 hf-redis。
---

# 缓存并发回填与持久化失效

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `cache.New(client, namespace)` 隔离环境，键含租户、权限和数据版本。为 `store.Remember` 指定 TTL 和期限，加载器可重复调用。刷新租约与 TTL 分开，`RememberAhead` 可能向其他请求返回尚未过期的旧值。
2. 提交后 `store.Delete` 可撤销旧加载资格。仅回调无法抵御崩溃。先用 `go doc github.com/hyperf/hf/modelcache` 核实包可用。用 `modelcache.NewInvalidations` 建队列并按 `q.Migration(version)` 建表，同事务 `q.Enqueue(ctx, tx, key)`，所有强约束读入口用 `memo.WithInvalidations(q)`。队列与路由使用同一主库池，失效键完全一致。漏登记和并发窗口仍需直读主库。
3. 需要单进程缓存时，使用 `cache.NewLocal(capacity, ttl)`，两个参数必须为正。按条目数淘汰，命中只更新 LRU 顺序，重新写入才重置 TTL。`Set` 和 `Get` 复制字节切片，按 `hit` 区分空值和未命中。实例由进程复用，跨进程失效需另行处理。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [缓存与租约](https://github.com/hyperf/hf-docs/blob/main/data/cache.md)
