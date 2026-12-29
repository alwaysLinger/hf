---
name: hf-di
description: 仅适用于 Go 框架 HF。两个实现如何按接口选一个？Resolve ambiguous HF dependency injection and scope factories. 并行任务的上下文复制选 hf-context。
---

# 选择接口实现与资源所有权

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 导出 `NewLocal() *Local` 或显式 `//hyperf:provide`，在工厂标 `//hyperf:bind Store` 指定实现。默认接口和具体类型共享实例，`separate` 分别缓存。无绑定时最高优先级并列会歧义。
2. 资源工厂用 `(*T, func() error, error)`，非空清理由容器接管。调用级服务用 `//hyperf:provide scoped` 与 `*di.Scoped[*T]`，仅在调用内 `Get(ctx)`。避免共享实例保存请求状态。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [依赖注入](https://github.com/hyperf/hf-docs/blob/main/core/di.md)
