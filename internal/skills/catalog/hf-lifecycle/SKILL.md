---
name: hf-lifecycle
description: 仅适用于 Go 框架 HF。依赖初始化一半失败如何回收？Roll back failed HF startup hooks and drain running work. 单次调用资源选 hf-context。
---

# 规划启动回滚与优雅停机

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 在构造函数或 `//hyperf:boot` 中向 `*kernel.Lifecycle` 追加具名 `kernel.Hook`，返回 Append 错误。Start 可取消，Stop 必须兼容半初始化，工厂与钩子只设一个释放者。
2. 模板的 `kernel.Run` 处理 SIGTERM。先 `app.BeginDrain()` 摘流，保留存活探针。自托管由宿主摘流、停止监听和关闭应用。按摘流延迟、在途请求、清理耗时留出终止预算。同步回调仅调用 `app.RequestShutdown()`，外层再等待。`app.Shutdown(ctx)` 超时不代表清理停止。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [应用生命周期](https://github.com/hyperf/hf-docs/blob/main/core/lifecycle.md)
