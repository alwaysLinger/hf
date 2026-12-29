---
name: hf-redis
description: 仅适用于 Go 框架 HF。接入 Redis、会话存储和故障切换。Configure HF Redis sessions and test multi-Sentinel failover. 模型失效策略选 hf-cache。
---

# Redis 客户端、会话与故障转移

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 单实例看地址、前缀、凭证来源与拨号、读写、等待超时，约束池上限。多 Sentinel 在应用中配置 go-redis 的 `redis.NewFailoverClient`，明确 MasterName、SentinelAddrs 与两套认证。连接与命令重试策略分别核实，写入结果不明先查账。
2. 先查 `go doc github.com/hyperf/hf/session`，随附版本可能无此包。`session.New` 共享调用方客户端，配置 Namespace、Name、正整秒 TTL。请求内 Load，发送响应前 Commit，登录切换轮换 ID。只在本地 HTTP 测试关闭安全 Cookie 要求。用 hf-observability 关联错误和连接指标。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [缓存与租约](https://github.com/hyperf/hf-docs/blob/main/data/cache.md)
