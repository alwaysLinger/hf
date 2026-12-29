---
name: hf-deployment
description: 仅适用于 Go 框架 HF。交付不依赖源码工作区的应用。Build, preflight and roll back an HF binary without a source workspace. 只定位旧命令选 hf-debug。
---

# 从独立制品预检、停机与回退

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 确认 `hf doctor .` 和 `hf check .` 后在无 dist 的构建副本运行 `hf build .`。连同 `SHA256SUMS` 验证制品。容器核对目标架构、CGO 动态库、证书和时区，配置与凭据从只读挂载提供，保留旧制品和相容配置。
2. 先用 `hf help build` 确认是否支持覆盖。默认构建拒绝已有 `dist/`。仅在确认可替换的构建副本中运行 `hf build --force .`（简写 `-f`）。要求旧目录仅含普通文件 `app` 和匹配的 `SHA256SUMS`，拒绝符号链接与额外文件。编译失败保留旧版，替换失败时核实回滚结果。替换期间目录可能短暂不可用，勿直接覆盖线上目录。
3. `./dist/app --help --json` 和 `./dist/app version --json` 可离线核对，注意 init 或重名业务命令。仅项目支持时运行 `./dist/app app preflight`，它会装配并检查依赖。摘流后留足在途处理和清理时间，回退前检查数据库兼容性。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [构建、部署与优雅停机](https://github.com/hyperf/hf-docs/blob/main/services/deployment.md)
