# M19 · 组件审计与回归记录

2026-12-24 · [M18 基线](https://github.com/huangdijia/hyperf-go/commit/47420b00529c9d9485013eba0f49f79f288b4ec4) · [迁移评估](../../docs/m19/README.md) · [Beta 准入](../../docs/m19/beta.md) · [108 组件矩阵](Hyperf_Go_M19_108组件迁移进度.csv)

## 怎样核对一行

1. [人工审计输入](scope.psv) 依次列出包名、优先级或类别、上游类文件名、上游资料、Go 实现、代表测试、验证范围、待补验收。`P0/P1/P2` 是部分迁移。`N` 指原生替代，`@` 开头表示直接使用语言或标准库。`X` 无实现。仅收录有缺口证据的现状，不根据文件数推算完成百分比。
2. [上游清单](upstream.json) 对照 v3.2.9 固定归档下的 108 个包，统计包内 `src/` 或 `output/` 的 2,011 个 PHP 文件。每包对 Composer 清单及上述文件按相对路径和 SHA-256 汇总摘要。记录代表文件与资料路径，资料单独计算摘要。上游 `memory.md` 为空，改用 3.2 变更记录并核对 `AtomicManager`。
3. [重放工具](../../scripts/m19-replay.py) 按包路径及测试名去重，解析 Go 的 JSON 测试事件。每个版本离线 99 项中 72 通过、27 跳过。另在 MySQL、Redis、PHP 及主从环境补跑 11 个原先跳过的代表测试，另增 1 个 ORM 回滚集成测试。最终 83 个不同代表测试在本轮通过，映射 89 个组件，15 个 P0 均在其中。`TestLiveHistory` 在矩阵对应两个配置源，所以 16 个仍跳过的测试对应 17 行。
4. [复核脚本](../../scripts/m19-records.py) 要求两个 Go 版本的记录一致，拒绝包名或测试漂移、错误的主线路径、缺失日志、P0 跳过和检查项缺失。每行的“验证范围”只描述对应场景，最后两列用于追溯历史来源。手工选择的代表入口不能为整包提供等价证明。

本轮本地没有重跑 PostgreSQL、AMQP、Kafka、NATS、NSQ、RPC 多路复用、三个 gRPC 包、Consul 与 Nacos 治理、Consul、etcd 及四种配置中心的 17 行代表测试。另行触发的 CI 结果以具体任务为准。SQL Server 只校验离线 SQL 生成，没有启动实例。

## 双版本记录

| 检查 | Go 1.26.12 | Go 1.27.0 |
| --- | --- | --- |
| 逐包代表用例，含明确跳过 | [audit-go126.txt](audit-go126.txt) | [audit-go127.txt](audit-go127.txt) |
| 框架专项，无 PHP，3 个 PHP 专项跳过 | [core-go126.txt](core-go126.txt) | [core-go127.txt](core-go127.txt) |
| 打开 PHP 对照，18 个测试全部执行 | [php-go126.txt](php-go126.txt) | [php-go127.txt](php-go127.txt) |
| 10 个 MySQL / Redis 用例及 1 个 PHP 模型事件对照 | [live-go126.txt](live-go126.txt) | [live-go127.txt](live-go127.txt) |
| GTID 主从延迟、回主与恢复 | [replica-go126.txt](replica-go126.txt) | [replica-go127.txt](replica-go127.txt) |
| 离线最小工程 | [demo-go126.txt](demo-go126.txt) | [demo-go127.txt](demo-go127.txt) |
| M18 公开 API 对比 | [api-go126.txt](api-go126.txt) | [api-go127.txt](api-go127.txt) |
| M18 离线项目升级、恢复与测试 | [upgrade-go126.txt](upgrade-go126.txt) | [upgrade-go127.txt](upgrade-go127.txt) |

Linux/amd64，PHP 8.4.27，Swoole 6.3.2，MySQL 8.4.13，Redis 8.0.2。日志中的临时目录名已归一化。对新旧版本的兼容检查覆盖 [1,248 条当前声明及字段](api.txt) 和 [54 条新增项](api-additions.txt)。[依赖清单](dependencies.csv) 由主模块和 CLI 的构建依赖生成。

## 复测

在仓库根目录分别切换两套 Go 工具链。需要已缓存或可下载的模块依赖以及支持竞态检测的编译环境。

~~~bash
make parity
make parity-audit
bash scripts/check.sh
~~~

`make parity-audit` 以固定测试清单检查这次运行，原先通过的顶层用例变为跳过会报错。单独运行 `python3 scripts/m19-records.py --check` 只核查已归档结果。要重新采集，使用 `python3 scripts/m19-replay.py`，保留输出首行工具链版本和所有跳过记录，审核变更后再生成矩阵。

在 Linux x86-64 新建隔离 PHP 环境。已准备运行时可直接指定绝对路径，跳过安装步骤。安装器会下载并校验固定归档，按 Composer 锁文件安装。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/hf-m19"
bash src/archive/m2/verify/php-runtime/setup.sh
make parity-php
python3 scripts/m19-records.py --upstream "$HYPERF_PHP_HOME/hyperf" --check
~~~

只在与 [CI](../../.github/workflows/ci.yml) 一致的全新本地测试环境执行下一组。MySQL 在 13306，Redis 在 16379。第二条使用上述 PHP 环境。第三条另起两个临时 MySQL 实例，要求非 root 用户、可用的 14306 和 14307 端口，以及 MySQL 命令行和服务端程序。使用非系统目录时设置 `M10_MYSQL_BASE`。

~~~bash
bash scripts/m19-live.sh
bash scripts/m10-check.sh php
bash scripts/m10-check.sh replica
~~~

以固定提交创建升级起点。

~~~bash
base=$(mktemp -d)
git archive 47420b00529c9d9485013eba0f49f79f288b4ec4 | tar -x -C "$base"
bash scripts/m19-api.sh "$base"
HF_UPGRADE_SOURCE="$base" HF_UPGRADE_FROM=M18 bash scripts/m7-release.sh
~~~

CI 的两种 Go 版本均执行代表测试、主模块和适配器检查。带 `[m19-live]` 的推送追加 PHP 源码核对、差分、MySQL 与 Redis 专项及主从延迟复测。`[m19-preview]` 追加 M6 到 M18 升级回退与 CLI 预览归档。
