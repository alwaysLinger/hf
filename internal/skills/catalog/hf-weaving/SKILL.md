---
name: hf-weaving
description: 仅适用于 Go 框架 HF。已有切面如何迁移又不改变调用行为？Migrate HF weave rules or explicit aspect chains without changing dispatch. 直接新增编译期绑定选 hf-aop。
---

# 保留原方法行为的切面迁移

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先用 `hf describe aspects` 分清 `//hyperf:weave` 生成的公开方法、`aspect.Bind` 返回的显式链和编译期 Bind。`hf make aspect note` 可生成独立示例。检查调用方走公开方法还是绕过链直接调用私有函数。
2. 规则优先级高的在外层。显式链省略 once 时可能多次委托，需多次 next 的目标不迁到单次委托模式。旧方案用 `hf weave ./modules/catalog` 更新包装及 `hf weave-check ./modules/catalog` 检查。逐个目标切换，避免同时定义两个入口。交付前按 hf-testing 对照迁移前后的业务结果。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [面向切面编程](https://github.com/hyperf/hf-docs/blob/main/core/aop.md) · [从 weave 迁移到编译期 AOP](https://github.com/hyperf/hf-docs/blob/main/core/aop-migration.md)
