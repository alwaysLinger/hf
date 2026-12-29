---
name: hf-http
description: 仅适用于 Go 框架 HF。新建带路径参数的订单查询接口。Build HF HTTP routes, groups and reverse links. 公开契约核对选 hf-api。
---

# 从声明到可访问的路由

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先用 `hf describe routes --method GET --json` 核对已有路径。新版骨架已声明 `GET /`，自定义首页请修改已有处理器，避免重复注册。
2. 参考 `hf make api users`，用 `//hyperf:route GET /orders/{id}` 标注处理器，`strconv.ParseUint(r.PathValue("id"), 10, 64)` 校验编号。`hf generate .` 后用 `hf describe routes --method GET --path /orders --json` 查声明位置。
3. 命名路由用 `web.NamedGroup` 和 `web.NewRouter`，合并到唯一的 `*web.Router` 提供器。`Router.URL` 传原始参数，处理文本时路径仅解码一次。运行时手工挂载的路由要发请求核实，测试分层选 hf-testing。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [路由](https://github.com/hyperf/hf-docs/blob/main/web/routing.md)
