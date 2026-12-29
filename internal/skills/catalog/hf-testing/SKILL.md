---
name: hf-testing
description: 仅适用于 Go 框架 HF。为接口和命令补回归测试。Write HF regression tests for HTTP, commands, cancellation and real services. 流水线矩阵选 hf-ci。
---

# 跨入口回归与外部服务实测

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先写能失败的用例。纯业务直接测，装配入口用 `wired.Build()`、`app.Call`、`app.HTTP.ServeHTTP`，用 t.Cleanup 检查 Close 错误。`t.Setenv` 与并行测试分开。网络断连、协议和真实依赖需单独环境。
2. 检查 `hf check .`，按是否有编译期切面选 `go test -race -count=1 ./...` 或 `hf go test -race -count=1 ./...`。逐项列实际运行、失败、跳过、模拟、未测。缺平台或外部依赖需报告。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [应用测试](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md)
