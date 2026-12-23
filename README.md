# hyperf-go

用 Go 逐阶段验证 Hyperf 的框架行为。主模块为 `github.com/huangdijia/hyperf-go`，当前验证至 M4。这里保留可执行原型、PHP 对照、已知差异和复测记录。原型使用本地测试账号、固定样例和故障注入，仅用于隔离环境。

| 阶段 | 文档与代码入口 |
| --- | --- |
| 计划、三轮评估、G0 至 G0-F | [归档索引](history/README.md) |
| M1 内核与 HTTP | [源码与验证](history/M1/README.md) |
| M2 装配与开发链路 | [独立基线](m3/baseline/README.md) |
| M3 数据、事务和缓存 | [源码、实测和复跑](m3/README.md) |
| M4 消息与进程 | [跨语言消费](async/queue.go) · [复测与切换说明](m4/README.md) · [实测记录](m4/evidence) |

## 本地验证

使用 Linux x86-64、Go 1.26.12 或 1.27.0、C 编译器、Python 3.10+ 和 Bash。根模块带有 Go 依赖源码，独立中间件模块首次编译需要下载锁定的依赖。

~~~bash
bash scripts/check.sh
go run ./cmd/hf inspect .
~~~

`check.sh core` 运行静态检查、竞态测试、生成一致性和新项目编译。`adapters` 独立检查 7 个子模块。`records` 在离线环境核对历史清单及跨语言实验断言。真实 MySQL 及 Redis 回归另用 `scripts/live.sh`，须先准备全新实例。归档阶段保留各自的模块路径，避免改写历史结果。

## 阶段提交

每阶段完成后按 [协作约定](AGENTS.md) 提交到 `main`。检查待提交文件后，可从已暂存的快照运行 `bash scripts/publish-stage.sh M5 "阶段摘要"`。脚本验证仓库、分支、远端基线和快照，运行检查后普通快进推送并回读远端。GitHub Actions 仅需读取代码，仓库写入由当前阶段执行者完成。

## 来源

[Hyperf v3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) · [官方文档](https://hyperf.wiki/3.1/) · [上游许可](LICENSE.hyperf)。固定依赖及第三方代码保留各自许可。
