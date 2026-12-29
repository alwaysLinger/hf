---
name: hf-debug
description: 仅适用于 Go 框架 HF。装配成功但应用报 unknown command 怎么办？Diagnose unknown command errors in HF tools and compiled applications. 修正 CLI 安装来源选 hf-cli。
---

# 分离工具、源码与旧部署包故障

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 记录实际工作目录、`type -a hf`、`hf version`、`hf doctor --system` 和 `go version -m ./dist/app`。区分 hf 子命令、`hf list --app` 的应用命令和 `./dist/app --help` 的构建快照。使用受信任的隔离副本，禁止用无参数启动来试探帮助。
2. 检查业务包是否参与装配，`hf explain ping` 追到声明。老模板缺命令不能靠工具自更新补齐。新版 `hf build .` 对可识别入口提供帮助，原生 Go 构建和过期产物需单独核对。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [hf 命令行](https://github.com/hyperf/hf-docs/blob/main/quick-start/cli.md)
