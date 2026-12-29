---
name: hf-graphql
description: 仅适用于 Go 框架 HF。实现批量查询和部分失败响应。Serve HF GraphQL queries with request-local batching and partial errors. OpenAPI 契约选 hf-api。
---

# 按请求批量加载 GraphQL 字段

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先查 `go doc github.com/hyperf/hf/src/graphql`。用 graphql-go 的 Schema 设置 `graphql.Endpoint`，配置正的 MaxBytes，路由中间件做授权，Handle 处理单个 JSON POST。仅按实际 schema 与依赖能力验收。
2. 在 Prepare 中为每个请求建 `graphql.NewLoader(ctx, limit, fetch)`，字段解析器直接返回 `loader.Load(key)` 的延迟函数。缺键可得 null，字段可空性决定错误传播。HTTP 200 仍检查 data、errors，限制可公开错误信息。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
