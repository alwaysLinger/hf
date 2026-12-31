# 定位实际运行的 hf 并选择升级渠道

hf 已更新，为什么命令还是旧的？旧部署包帮助故障选 [hf-debug](hf-debug.md)。

Diagnose PATH and update or roll back the HF CLI.

## 实施步骤

1. 用 `type -a hf`、`hf version`、`hf doctor --system --json` 对照当前工具路径、来源、构建 Go 与实际选中的 Go。核对 GOBIN、shell 缓存、代理能见版本，路径脱敏，勿粘贴代理凭证。用 `hf list --json` 或 `hf help` 比较能力。
2. 用 `hf update --check --channel main` 核对伪版本及提交前缀。若代理仍报告同版，确认允许直连后用 `hf update --check --channel main --direct` 复核。仅本次为 HF 增加 `GONOPROXY` 规则，其他依赖及校验策略不变。稳定渠道无正式版时保留当前程序。
3. 更新前核实同目录的 `.hf.previous`。每次替换都只保留上一份，包括用 `hf update --force`（简写 `hf update -f`）重装同版。重装不能与 `--check` 或 `--rollback` 同用。`go install` 会留下旧备份。若来源、权限可信且 `go version -m` 显示旧入口 `github.com/hyperf/hf/src/cmd/hf`，按命令行手册“另存旧入口的备份”操作后重试。未知文件保持原样，不执行或移动。
4. 固定提交时，将 `REVISION` 设为完整提交号，在应用外用 `target=$(GOWORK=off go list -m -f '{{.Version}}' "github.com/hyperf/hf@$REVISION")` 解析精确版本。用 `hf update --check --version "$target" --json` 核对安装路径和版本方向。获准后运行 `hf update --version "$target"`。显式版本允许降级。
5. 用 `hf skills` 查看受管版本和入口。Skills 1.2.0 将 `hf-framework` 改为 `hf-assistant`。先升级 CLI，用 `hf skills update --dry-run` 核对变更，遇到冲突先另存本地文件。升级后同步修改脚本和显式调用。通过 `npx skills` 安装的入口用原工具移除旧名，再按新名安装。应用升级先做 `hf upgrade --plan --json`，按 `data.framework.kind` 核对依赖来源。出现 `missing_framework` 时检查最近的 `go.mod` 是否声明了 `github.com/hyperf/hf`，另行验证实际依赖与重建。

使用 `hf new --with rabbit` 生成带 RabbitMQ 发布器的最小应用，预先准备好 AMQP 模块缓存或可用的模块代理。

用 `--require` 选择运行时时，遇到 `framework_incompatible` 应改用具备所需组件的版本，或省略该选项使用随附运行时。升级已有工程时对照组件导入、Redis 实际写入库和 MySQL 连接池。

## 核验

用 `hf help update` 确认选项。在独立副本中对比升级前后的 `hf version` 和构建信息，确认备份与原工具逐字节一致。需要回退时，`hf update --rollback` 离线交换当前工具与同入口的可信备份。复核原工具摘要，重跑应用测试。两次操作均应保留源码、模块、随附运行时、生成物、部署文件和已装 Skills。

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
