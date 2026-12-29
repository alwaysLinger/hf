# 定位实际运行的 hf 并选择升级渠道

hf 已更新，为什么命令还是旧的？旧部署包帮助故障选 [hf-debug](hf-debug.md)。

Diagnose PATH and update or roll back the HF CLI.

## 实施步骤

1. 用 `type -a hf`、`hf version`、`hf doctor --system --json` 对照当前工具路径、来源、构建 Go 与实际选中的 Go。核对 GOBIN、shell 缓存、代理能见版本，路径脱敏，勿粘贴代理凭证。用 `hf list --json` 或 `hf help` 比较能力。
2. `hf update --check --channel main` 关注解析后的精确伪版本及提交前缀。若代理仍报告同版，确认允许直连后用 `hf update --check --channel main --direct` 复核。仅本次为 HF 增加 `GONOPROXY` 规则，其他依赖及校验策略不变。`hf update --force`（简写 `hf update -f`）只强制安装选定版本。先用 `hf help update` 核对当前 CLI 支持的参数，不与 `--check` 或 `--rollback` 同用。稳定渠道无正式版时保留当前程序。获准替换后复查版本、能力和同目录备份，按需 `hf update --rollback`。
3. 如果 `hf update` 因旧入口的 `.hf.previous` 停止，先核对来源、所有者和权限，用 `go version -m` 确认旧入口为 `github.com/hyperf/hf/src/cmd/hf`。按命令行手册“另存旧入口的备份”一节将确认可信的备份另存到空目录，再重试更新。不要执行或覆盖旧文件。`go install` 会留下旧备份，`--rollback` 只接受当前入口。
4. `hf skills` 查看本地受管技能。源码位于 `skills/hf-framework/`，旧 CLI 需先升级才能在线读取新目录。若已用 `npx skills` 安装，继续用原工具管理该目录。应用升级先做 `hf upgrade --plan --json`，另行验证依赖与重建。工具升级不会自动更新项目模板、装配或已交付程序。

使用 `hf new --with rabbit` 生成带 RabbitMQ 发布器的最小应用，预先准备好 AMQP 模块缓存或可用的模块代理。

## 核验

在目标版本运行 `hf help update`，核对是否支持选渠道、直连复核、指定版本、同版重装和回退。

## 场景一 · 两个工具共存

- 前置 两份不同版本的受信二进制放临时目录。
- 操作 只在子 shell 调整 PATH 顺序，重开 shell 或清空命令缓存，分别运行 `hf version` 与 `hf list`。
- 预期 首个路径决定能力，同一应用内容未变。
- 失败与清理 若仍不符，检查别名和绝对路径，退出子 shell。

## 场景二 · 渠道边界

- 前置 获准查询的测试代理，含主线伪版本但无正式标签，记录工具摘要。准备一个可直连的测试仓库，使其主线比代理缓存新。
- 操作 分别执行 `hf update --check --channel main`、`hf update --check --channel main --direct --json` 和 `hf update --check --channel stable`。
- 预期 代理同版时提示缓存可能滞后，直连 JSON 显示新目标，稳定渠道明确失败。三次查询后工具摘要不变。
- 失败与清理 先区分网络错误和无候选，恢复代理设置，不自动切换渠道。

## PHP 对照边界

- 部分迁移 · `hyperf/devtool`

主线手册 · [安装](https://github.com/hyperf/hf-docs/blob/main/quick-start/install.md) · [hf 命令行](https://github.com/hyperf/hf-docs/blob/main/quick-start/cli.md) · [为 AI 编程助手安装 HF 技能](https://github.com/hyperf/hf-docs/blob/main/quick-start/skills.md)
