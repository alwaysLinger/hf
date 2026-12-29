# 限制上传并安全保存或交付文件

实现受限上传与文件下载？常规 JSON 响应选 [hf-response](hf-response.md)。

Limit HF multipart uploads and serve files or signed object URLs.

## 实施步骤

1. 认证后挂 `web.Upload(web.UploadLimits{...})`，限制 MaxBytes、MaxFileBytes、MaxFiles 和 AllowedTypes。`web.Uploads(r)` 取文件，`file.Open()` 后关闭。检查完整内容，处理器返回前复制到业务存储。
2. `filesystem.NewLocal(dir)` 用服务端生成的相对键，检查 Put、Open、Close。`filesystem.NewObjects` 需提供受信 SDK 的 Signer。`SignedURL` 绑定方法、键和短 TTL，不记录完整链接，过期由存储端验证。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/web.UploadLimits`，核对整包、单文件、数量及临时目录选项。

## 场景一 · 上传与下载往返

- 前置 隔离目录和合法小图片，独享路由 /photos。
- 操作 `curl -F 'photo=@cup.png' http://127.0.0.1:18003/photos`，按返回的业务键重新打开，核对摘要，再试 `../outside`。
- 预期 正常内容一致，临时文件已清，越界键被拒。
- 失败与清理 关闭所有读流、本地存储和监听，删除本次业务对象。

## 场景二 · 失败不留半批

- 前置 专用小配额 TempDir、计数处理器、可控时间的模拟对象端。
- 操作 分别超过 `MaxBytes` 和临时配额，另让对象端拒绝过期的 `SignedURL`。
- 预期 上传失败均不执行业务，临时目录无残留，过期下载被拒。模拟不代表真实 SDK。
- 失败与清理 记录状态与残留数，不填满系统盘，回收专用目录和对象端。

## PHP 对照边界

- 部分迁移 · `hyperf/filesystem`

主线手册 · [请求与输入校验](https://github.com/hyperf/hf-docs/blob/main/web/request.md)
