---
name: hf-php-migration
description: 仅适用于 Go 框架 HF。把 PHP Hyperf 模块迁到 HF。Map PHP Hyperf components to HF packages, native Go alternatives and gaps. 已有具体切面迁移选 hf-weaving。
---

# 从 PHP 组件契约确定 Go 替代范围

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 从 composer.lock 和调用点固定 PHP 包版本、入口、输入、输出、异常与副作用，按应用锁定的 HF 版本查 `go doc`。每个用例记录 Go 路径、对照方式和证据。框架仓库可查组件矩阵，独立应用不依赖历史目录。
2. 有实测差异就列出部分迁移或缺口。`hyperf/reactive-x` 缺 Observable 语义，`hyperf/config-aliyun-acm` 缺专用驱动。PHP IDE 桩和协程兼容短函数的运行时前提已消失，仍需单独验证 Go 工具体验和并发行为。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [单服务支持范围](https://github.com/hyperf/hf-docs/blob/main/core/support.md)
