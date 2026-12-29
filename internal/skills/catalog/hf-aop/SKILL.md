---
name: hf-aop
description: 仅适用于 Go 框架 HF。给指定方法加编译期审计。Generate, explain and test HF compile-time AOP bindings and Match exclusions. 迁移旧的公开包装方法选 hf-weaving。
---

# 编译期织入与目标审计

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 确认 `go doc github.com/hyperf/hf/aop` 与构建工具匹配。先 `hf aop gen --dry-run --kind around --name Audit ./modules/catalog Reader.ReadOne`，核对写入范围后去掉 --dry-run。先选显式 Bind，批量 `aop.Match("Reader.Read*")` 须检查误命中及 Exclude，拒绝泛型或变参目标。
2. 看 `hf aop explain ./modules/catalog Reader.ReadOne` 的优先级与参数、`hf aop preview ./modules/catalog Reader.ReadOne` 的入口、`hf aop usages ./modules/catalog Audit` 的反向引用。每层只委托一次，`aop.Require` 在漏织入时于包初始化触发 panic，单看构建成功无法确认生效。
3. 在可回退副本试 `hf aop sync ./modules/catalog`。注释仅供审查，验证必须走 `hf go test -race -count=1 ./...` 和实际构建。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [编译期 AOP 完整示例与 API 手册（`aop`）](https://github.com/hyperf/hf-docs/blob/main/core/aop-examples.md)
