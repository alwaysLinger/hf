---
name: hf-http-client
description: 仅适用于 Go 框架 HF。调用外部 HTTP 服务如何设超时？Configure HF HTTP clients, TLS and cancellation of individual HTTP/2 streams. 入站路由选 hf-http。
---

# 出站请求与 HTTP/2 多路复用

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 普通请求复用 `http.Client`，用 `http.NewRequestWithContext` 传期限。严格 HTTP/2 用 `httpclient.NewHTTP2`，配置受信证书及 Timeout，默认要求 TLS，不降级 HTTP/1，不自动跟随跳转。仅隔离场景显式启用 AllowH2C。
2. 只接受可信目标，检查状态、协议与数据上限。成功取得响应后，即使读正文报错也要关闭 `resp.Body`，避免循环中累积 defer。停机调用 `CloseIdleConnections()`。不要因一条流取消关闭共享连接。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
