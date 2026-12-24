# M17 · 服务接口与开发体验验收

2026-12-24。在同一 Go monorepo 上验证服务生成、依赖装配、调用隔离与升级兼容性。历史对照为 [M16 固定提交](https://github.com/huangdijia/hyperf-go/commit/6cb55d08d7c3fe571eada8e004d6ac5e681d5f6c)。[使用指南](../../docs/m17/README.md) · [108 组件进度](Hyperf_Go_M17_108组件迁移进度.csv) · [公开 API](api.txt) · [变化](api-additions.txt) · [依赖清单](dependencies.csv)

## 专项结果

下表为 Linux amd64 的本地执行记录。分别使用 Go 1.26.12 与 1.27.0，临时目录已替换为占位符。每行有两份独立输出。全仓检查、跨平台打包与容器结果以 [CI](https://github.com/huangdijia/hyperf-go/actions/workflows/ci.yml) 对应提交为准。

| 检查 | 通过条件与实测 | Go 1.26.12 | Go 1.27.0 |
| --- | --- | --- | --- |
| 核心合约 | 12 个顶层竞态测试覆盖配置类型与校验、资源初始化失败、四类调用的异常与清理、API 反例、生成冲突回滚 | [日志](core-go126.txt) | [日志](core-go127.txt) |
| 独立应用 | 空模块缓存离线生成两个服务。一个迁出为独立组件并接回。32 组并发输入各经四个入口，每版核对 128 次调用。移除外部组件后，另一个服务和共用传输保留 | [日志](demo-go126.txt) | [日志](demo-go127.txt) |
| 部署联测 | 服务预设加 `greeting`，独立配置目录与构建产物。MySQL 8.4.13 写入、缓存读取、Redis 8.0.2 任务接管、确认和退出均通过 | [日志](live-go126.txt) | [日志](live-go127.txt) |
| API 对照 | 1,163 条旧记录全部保留，新增 21 条，共 1,184 条。额外对照 237 项旧类型约束，含结构体位置、可比性与方法集 | [日志](api-go126.txt) | [日志](api-go127.txt) |
| 应用回滚 | M16 离线应用切换本地代理中的当前模块，运行旧测试，再回到 M16。还原后文件清单逐字节相同，测试通过 | [日志](upgrade-go126.txt) | [日志](upgrade-go127.txt) |

[迁移进度脚本](../../scripts/m17-records.py) 在 M16 的 108 行上更新本轮相关的 15 行，其他行沿用原有证据。公开清单覆盖 66 个包。依赖清单沿用 34 个外部模块，其中 CLI 引入 1 个。此次没有重新运行 PHP 差分、SQL Server 或生产负载验证。

## 应当如何解读结果

- [四入口测试](../../src/fixtures/m17/entries_test.go.tmpl) 在同一进程内检查每次调用都拿到独立依赖。错误输入分别映射为 HTTP 422、RPC -32602、命令错误和永久任务错误。这组计数用于核对隔离与输入输出，不能换算成吞吐量。
- [配置与资源](../../docs/m17/options.md) 覆盖嵌套结构、类型越界、错误脱敏和部分初始化失败。[调用测试](../../docs/m17/lifecycle.md) 主动注入清理失败，日志中的相应错误用于验证已完成的外部操作不会因此重做。
- [Redis 实测](../../scripts/m17-flow.py) 让一个模拟消费者读取后不确认，用 `XCLAIM IDLE` 将闲置时间提前至接管阈值，再由真实 Worker 通过 `XAUTOCLAIM` 接管。`XPENDING` 从 1 降至 0。同内容重复投递生成一致的结果文件。未知任务让进程以错误退出，消息仍待确认。`serve`、`jobs:work` 和原有 `worker` 在正常路径收到 SIGTERM 后退出码均为 0。
- 队列保证至少一次投递。示例按任务 ID 写文件，相同 ID 的不同内容可能覆盖，实际业务需自行做幂等与死信处置。示例 HTTP 未加鉴权。详见[任务运维](../../docs/m17/streams.md)。
- [API 检查](../../docs/m17/compatibility.md) 用 9 个破坏性变更和 1 个允许扩展做反例与正例测试。检查限于静态声明与所列类型约束，不能证明语义、线上协议或所有构建目标保持兼容。

## 复现

在仓库根目录使用全历史检出，准备对应工具链和模块缓存。下面的基线命令只读固定版本，临时目录用完即可删除。

~~~bash
set -eu
old=$(mktemp -d)
trap 'rm -rf -- "$old"' EXIT
git archive 6cb55d08d7c3fe571eada8e004d6ac5e681d5f6c | tar -x -C "$old"
make contracts
bash scripts/m17-api.sh "$old"
HF_UPGRADE_SOURCE="$old" HF_UPGRADE_FROM=M16 bash scripts/m7-release.sh
python3 scripts/m17-records.py --check
bash scripts/check.sh
~~~

`make contracts-live` 会写入数据。只能在可丢弃的回环实例上运行，MySQL 端口 13306、数据库 `m3test`，Redis 端口 16379。连接参数见[测试脚本](../../scripts/m17-flow.py)和 [Actions](../../.github/workflows/ci.yml)。普通全仓检查不连接这两个实例。

提交标记 `[m17-live]` 启用 M16 和 M17 数据联测，`[m17-preview]` 请求 M6 至 M16 的升级回滚与四个平台的 CLI 预览包。不会打版本标签或创建正式 Release。
