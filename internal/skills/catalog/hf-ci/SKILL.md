---
name: hf-ci
description: 仅适用于 Go 框架 HF。让独立项目每次合并都能验证。Validate generated HF wiring, Go toolchains and pinned module consumption in CI. 线上制品核对选 hf-deployment。
---

# 让独立应用的验收可复现

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 按 go.mod 最低版和项目流程选工具链，候选版单列。记录 `go env GOVERSION GOWORK` 和 `hf version`，锁定构建工具及依赖。独立消费项目先 `GOWORK=off GOTOOLCHAIN=local hf check .`，不要先生成掩盖过期文件。
2. 干净副本中生成再比对受管文件、未跟踪项及 `go mod tidy -diff`。区分随附运行时与固定版本消费，均需编译测试。框架仓库另保留自身工作区验证。竞态需要支持平台和 C 编译器，切面用 hf go 路径。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [应用测试](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md)
