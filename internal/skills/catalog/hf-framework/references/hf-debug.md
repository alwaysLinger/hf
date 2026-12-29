# 分离工具、源码与旧部署包故障

装配成功但应用报 unknown command 怎么办？修正 CLI 安装来源选 [hf-cli](hf-cli.md)。

Diagnose unknown command errors in HF tools and compiled applications.

## 实施步骤

1. 记录实际工作目录、`type -a hf`、`hf version`、`hf doctor --system` 和 `go version -m ./dist/app`。区分 hf 子命令、`hf list --app` 的应用命令和 `./dist/app --help` 的构建快照。使用受信任的隔离副本，禁止用无参数启动来试探帮助。
2. 检查业务包是否参与装配，`hf explain ping` 追到声明。老模板缺命令不能靠工具自更新补齐。新版 `hf build .` 对可识别入口提供帮助，原生 Go 构建和过期产物需单独核对。

## 核验

在目标版本运行 `hf doctor --system --json`，记录工具的绝对路径和构建来源，分享前隐藏个人路径。

## 场景一 · 帮助仍旧

- 前置 保留旧部署包的摘要，使用独立无 dist 副本。
- 操作 运行 `hf check .` 后重建，分别比较旧程序与 `./dist/app --help --json` 及 `hf list --app --json`。
- 预期 判定差异来自实际路径、模板、构建工具还是旧制品，新包应与同条件源码清单一致。
- 失败与清理 记录最小复现与构建入口，验证后按 [hf-deployment](hf-deployment.md) 交付，勿覆盖原件。

## 场景二 · 声明冲突

- 前置 副本内已有 ping，另有可修改的测试命令。
- 操作 故意改成同名后执行 `hf generate .`，恢复唯一名称，再跑 `hf check .` 和 `hf run ping --help`。
- 预期 冲突可定位，改正后源码入口帮助可用。直接 `hf ping` 仍非应用调用方式。
- 失败与清理 撤销本次业务改名，重新生成，保留原有自定义命令。

主线手册 · [hf 命令行](https://github.com/hyperf/hf-docs/blob/main/quick-start/cli.md)
