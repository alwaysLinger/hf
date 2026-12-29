---
name: hf-validation
description: 仅适用于 Go 框架 HF。表单与 JSON 同名字段为什么校验不同？Bind HF JSON or form requests and validate nested fields. 路由鉴权链选 hf-middleware。
---

# 明确输入来源、授权和关联规则

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. `hf make request note` 后显式调用生成的 Bind，填入授权函数，缺省拒绝。扁平输入用 `web.Bind` 和 `bind:"path,id"` 等标签，正文仅选 json 或 form 一种。`web.Inputs(r)` 查询存在性，勿把缺失、空串、零混作一个值。
2. 嵌套对象用 `web.BindJSON` 配合 `validation.FormRequest`。`lines.*.address` 上 `validation.RequiredIf("lines.*.delivery", "ship")` 关联同一行。全局大小限制之外另设端点上限。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [请求与输入校验](https://github.com/hyperf/hf-docs/blob/main/web/request.md) · [数据校验](https://github.com/hyperf/hf-docs/blob/main/core/validation.md) · [生成中间件、请求校验、切面和监听器](https://github.com/hyperf/hf-docs/blob/main/quick-start/generators.md)
