---
name: hf-middleware
description: 仅适用于 Go 框架 HF。为路由组增加鉴权和审计。Order HF middleware, short-circuit requests and prevent duplicate delegation. 字段规则选 hf-validation。
---

# 安排多层鉴权与审计

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 从 `hf make middleware note` 复制包装模式，创建文件不会自动挂载。顺序为应用全局、路由器全局、外组、内组、路由、处理器，响应反向返回。JSON 预处理可能更早拒绝，404 与 405 也会经过全局层。
2. 组内依次用 `web.Bearer(verify)` 和 `web.RequireScopes("orders:read")`。通过后只调用一次 `next(r)`。用 `r.WithContext(ctx)` 传递派生上下文，审计仅记状态与耗时，请求数据不要放共享闭包。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [中间件](https://github.com/hyperf/hf-docs/blob/main/web/middleware.md)
