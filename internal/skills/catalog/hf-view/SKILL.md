---
name: hf-view
description: 仅适用于 Go 框架 HF。实现多语言页面和模板渲染。Render localized HF pages and migrate supported Blade directives. 金额和日期格式预处理选 hf-toolkit。
---

# 翻译与可信 HTML 模板

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `translation.New` 或 `translation.FromJSON` 建不可变目录，按请求传语言，`Get` 替换变量，`Choice` 按数量选择。`view.New` 预编译可信 HTML 模板，`Render` 只传所需数据，保留上下文转义。
2. `viewengine.Blade` 只转换受支持的输出、条件与包含指令，如 `{{ $name }}` 和 `@if($paid)`。不运行 PHP，先列出包含关系，拒绝循环、未解析引用、原始输出和不支持的表达式。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
