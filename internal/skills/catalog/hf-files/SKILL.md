---
name: hf-files
description: 仅适用于 Go 框架 HF。实现受限上传与文件下载。Limit HF multipart uploads and serve files or signed object URLs. 常规 JSON 响应选 hf-response。
---

# 限制上传并安全保存或交付文件

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 认证后挂 `web.Upload(web.UploadLimits{...})`，限制 MaxBytes、MaxFileBytes、MaxFiles 和 AllowedTypes。`web.Uploads(r)` 取文件，`file.Open()` 后关闭。检查完整内容，处理器返回前复制到业务存储。
2. `filesystem.NewLocal(dir)` 用服务端生成的相对键，检查 Put、Open、Close。`filesystem.NewObjects` 需提供受信 SDK 的 Signer。`SignedURL` 绑定方法、键和短 TTL，不记录完整链接，过期由存储端验证。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [请求与输入校验](https://github.com/hyperf/hf-docs/blob/main/web/request.md)
