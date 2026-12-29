# M52 · HF 官方 Skills 与独立更新

[路线](../ROADMAP.md) · [使用手册](../../docs/quick-start/skills.md) · [技能选择抽查](routing.md) · [内容清单](catalog.json) · [任务与组件映射](../../scripts/m52-catalog.json) · [108 组件矩阵](Hyperf_Go_M52_108组件迁移进度.csv)

## 基线与范围

本期与 M51 的应用负载校准并行，按交付顺序先提交 M52。以 [717ee977aa976cdbc9e4a6597da06382a8ab9459](https://github.com/hyperf/hf/commit/717ee977aa976cdbc9e4a6597da06382a8ab9459) 和 [合并检查](https://github.com/hyperf/hf/actions/runs/52417910259) 为基线。#5 的编译期切面已纳入指引。以开始时已验收的 [M50](../m50/README.md) 矩阵为历史输入。没有重新分类，也没有用技能文档替代 Go 或 PHP 的行为验证。M51 的校准结果独立复算。

新增 `hf skills` 以及 `install`、`update`、`uninstall`，覆盖 Codex 和 Claude Code 的项目与用户目录。使用 Go 1.26 标准库和既有 x/mod 依赖，安装器与本地签发工具均为内部包。没有增加应用运行时、模板依赖或修改[公开 API](../api.txt)。单独维护技能内容版本，初始为 1.0.0。此编号不表示框架发布。

## 内容验收

八组各六项，每项有一篇 SKILL.md 和一份 references/checks.md。每份参考包含两种带前置、操作、预期和失败清理说明的场景。目录检查复核名称、中英文描述、相邻任务的排除条件、相对引用、已存在的命令和包路径。

| 任务 | 技能 |
| --- | --- |
| 项目与工具 | project、cli、dev、components、modules、commands |
| 核心运行时 | config、di、context、events、lifecycle、toolkit |
| HTTP 与接口 | http、validation、middleware、response、api、files |
| 数据与一致性 | database、orm、migrations、cache、redis、data-recovery |
| 任务与 RPC | queue、brokers、queue-recovery、schedule、rpc、grpc |
| 外部系统 | discovery、governance、config-center、realtime、http-client、search |
| 切面与迁移 | aop、weaving、graphql、view、php-migration、debug |
| 验证与交付 | testing、ci、observability、sentry、performance、deployment |

名称统一加 `hf-` 前缀。48 个既有工具命令、35 篇原有主题、108 个上游组件均可查到对应入口。静态映射保留部分迁移、Go 原生替代、无需迁移和未实现的实际边界。内容检查没有逐一执行 96 个场景，尤其不代表用真实代理、外部数据源或模型验证了所有说明。PHP 固定参照和历史差异见 [M49 支持复核](../m49/support.md)。

## 分发与可恢复性

- 默认安装可用 CLI 内置版本。默认在线更新使用 Go 解析 HF 主线的精确模块与 ZIP 校验和，在独立临时目录读取技能数据。不会执行下载到的程序。Go 渠道沿用用户设置的模块来源和校验策略。与独立索引不同，模块源没有额外的发布序号和签名有效期。
- 签名渠道由用户显式提供 HTTPS 索引地址和 Ed25519 公钥，公钥须带外核对。索引和 ZIP 同目录，不跟随重定向。核对协议、签名、序号、有效期、包版本、体积、摘要和清单。缓存下限按公钥区分，不能防止本机用户主动清除缓存。清单摘要用于发现本地变动，不能替代发布者签名。
- 可在持有授权密钥的发布环境使用 `go run ./src/internal/skillpack --out NEW_DIR --sequence N --expires RFC3339`。从标准输入读取 32 字节 Ed25519 seed 的标准 Base64 编码。工具生成当前单版索引、ZIP、离线包和公钥文件，不上传。每次重新签发须提高序号，历史版本需要另行维护兼容的多版本索引。测试只使用临时密钥。没有创建正式签名身份、仓库、标签或发行包。
- 以受管文件摘要和目录锁为边界。手改、冲突、目录别名、越界、过期或无效签名均须保留原安装。更新保留上一份校验过的备份，回滚无需网络。通过事务日志恢复写入中断，多个目录之间没有对外提供单次原子可见性。助手读取期间建议先结束更新再重载。
- 离线分发、测试代理和真实 HTTPS 发布渠道分别验收。没有正式渠道时不把本地 TLS 测试登记为线上发行。客户端可发现文件也不能证明助手一定触发或正确完成任务。

## 复测

使用完整仓库、Go 1.26.12 或 1.27.0 运行以下命令。Go 1.28 RC1 纳入兼容性检查。固定版本安装使用临时文件代理和本机 Go 依赖缓存。首次运行可能下载 Go 依赖。所有演练均使用临时目录。

~~~sh
export GOWORK=off GOTOOLCHAIN=local
python3 -B scripts/m52-catalog.py
python3 -B scripts/m52-check.py
python3 -B scripts/check-layout.py
go test -race -count=1 ./src/internal/skills ./src/internal/skillpack ./src/cmd/hf
bash scripts/m52-skills.sh
bash scripts/m52-scenarios.sh
python3 -B scripts/m48-module.py --git
bash scripts/check.sh
~~~

本地装有支持 `skills/list` 的 Codex CLI 时，可另运行以下检查。使用临时 HOME 与 CODEX_HOME，关闭用户配置继承，不发起模型请求。安装后检查名称和实际路径，卸载后重新发现应归零。

~~~sh
work=$(mktemp -d)
GOWORK=off GOTOOLCHAIN=local go build -o "$work/hf" ./src/cmd/hf
python3 -B scripts/m52-discovery.py "$work/hf"
~~~

验收须同时核对安装器单测与竞态、固定版本安装、两个不同技能版本、项目和全局隔离、未授权修改拒绝、失败后原文件、离线回退及内置应用构建。按最终提交的工作流标记 `[m52-live]` 核查专项，各版本均须成功。阶段交付按同一 SHA 的 Actions 核对。

## 推送前实测

- Linux/amd64 上用 Go 1.26.12、1.27.0、1.28rc1 分别运行安装器、签发和 CLI 专项。每版 34 个顶层测试通过，日志无跳过。包括回环 TLS 签名索引、断网、无效签名、过期和重放、畸形归档、链接冲突、只读与互斥、取消、写入失败和中断恢复。写入空间耗尽使用错误注入，没有填满主机磁盘。
- 三版均用隔离的 Go 文件代理安装固定 CLI，在随附运行时和固定依赖的应用中将技能包从 1.0.0 更新到测试用 1.1.0，再断网回滚。只变更预期的一个技能文件，核对命令工具摘要与应用依赖文件不变。两个应用均可生成命令及模块、列路由、执行命令、构建和读取帮助。测试包不上传。
- Codex CLI 0.172.0-alpha.2 在临时项目和临时用户目录中分别发现 48 项，路径与完整描述一致。各自卸载后返回 0 项 HF 技能。Claude Code 只验文件布局和生命周期，未运行客户端。见[单项和组合选择差异](routing.md)。
- Go 1.26.12 的八组离线任务覆盖订单服务、切面迁移前后审计、提交结果未知、旧值回填、发券幂等、部署入口、合成 p99 和 Socket.IO 回环。10 次 Go 测试入口全部实际运行并通过。对照原生构建和 hf 构建的入口，未使用历史二进制。数据故障与消息回执使用模拟，未实测外部系统切换、PHP 互通或助手在客户端内自主完成这些任务。
- 按并行交付顺序，先推送技能内容、安装器与上述专项，再与 M51 合并核对两个稳定版的全仓回归及三版 Actions。线上签名渠道和全部 96 个场景的端到端验证仍有待独立安排。

## 依赖清单复核

[首次全仓检查](https://github.com/hyperf/hf/actions/runs/52428673182) 的核心回归在依赖清单比对处受阻。模块更新使用现有 `golang.org/x/mod/sumdb/dirhash` 核对 ZIP 的 Go 校验和。x/mod v0.30.0 的引用包数由 5 增至 6，模块版本、GoSum、LICENSE 和 PATENTS 摘要均不变。保留 [M42 固定快照](../m42/dependencies.csv)，当前[依赖清单](dependencies.csv)由 `python3 scripts/m7-licenses.py --check` 核对，仍为 34 个外部模块、CLI 1 个、44 份许可及声明文件。最终按修正后同一提交的全部必需任务验收。
