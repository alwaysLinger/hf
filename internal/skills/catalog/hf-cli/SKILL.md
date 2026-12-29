---
name: hf-cli
description: 仅适用于 Go 框架 HF。hf 已更新，为什么命令还是旧的？Diagnose PATH and update or roll back the HF CLI. 旧部署包帮助故障选 hf-debug。
---

# 定位实际运行的 hf 并选择升级渠道

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 用 `type -a hf`、`hf version`、`hf doctor --system --json` 对照当前工具路径、来源、构建 Go 与实际选中的 Go。核对 GOBIN、shell 缓存、代理能见版本，路径脱敏，勿粘贴代理凭证。用 `hf list --json` 或 `hf help` 比较能力。
2. `hf update --check --channel main` 关注解析后的精确伪版本及提交前缀。`--force` 只强制安装选定版本。稳定渠道无正式版时保留当前程序。获准替换后复查版本、能力和同目录备份，按需 `hf update --rollback`。
3. `hf skills` 单独查看本地技能状态，先确认版本支持。应用升级先做 `hf upgrade --plan --json`，另行验证依赖与重建。工具升级不会自动更新项目模板、装配或已交付程序。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [安装](https://github.com/hyperf/hf-docs/blob/main/quick-start/install.md) · [hf 命令行](https://github.com/hyperf/hf-docs/blob/main/quick-start/cli.md) · [为 AI 编程助手安装 HF 技能](https://github.com/hyperf/hf-docs/blob/main/quick-start/skills.md)
