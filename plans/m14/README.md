# M14 · 配置与可观测性验收

[接入与演练](../../docs/m14/README.md) · [108 组件矩阵](Hyperf_Go_M14_108组件迁移进度.csv) · [配置策略](../../docs/m14/config.md) · [指标与日志](../../docs/m14/signals.md) · [追踪导出](../../docs/m14/otlp.md) · [复核程序](../../scripts/m14-records.py)

本轮在 Linux amd64 上，以 M13 提交 [8473a72](https://github.com/huangdijia/hyperf-go/commit/8473a72f1967a1cf272d3aed8ccd44039a22fe91) 为基线。两版 Go 各保留五组记录，均通过。矩阵更新 15 行，其余 93 行保留原证据和边界。108 是清单总数，不能换算成功能兼容率。

| 验证范围 | Go 1.26.12 | Go 1.27.0 | 关键断言 |
| --- | --- | --- | --- |
| 配置、SDK 与并发 | [记录](core-go126.txt) | [记录](core-go127.txt) | 21 个顶层测试。16 个并发恢复操作仅提交一次，20 个并发结束调用仅计数一次，部分拒绝不重传 |
| 配置中心 | [记录](centers-go126.txt) | [记录](centers-go127.txt) | etcd 3.5.21、Nacos 1.4.7、Apollo Config Service 2.4.0 三个独立服务 |
| 三进程回执 | [记录](live-go126.txt) | [记录](live-go127.txt) | 真实 MySQL 8.4、Redis 8.0 与 Collector 0.143.0，核对请求、消息确认和实际导出文件 |
| 离线应用 | [记录](demo-go126.txt) | [记录](demo-go127.txt) | `hf new` 后搬迁目录，空模块缓存且禁用代理，启用配置和日志指标，无需 SDK |
| M13 升级与回退 | [记录](upgrade-go126.txt) | [记录](upgrade-go127.txt) | 本地代理安装预览版，旧项目升级后再还原，核对原装配清单和测试 |

## 结果如何判定

- etcd、Nacos 从 A 更新到 B，再固定到 A。源端发布非法值时恢复失败，进程仍用 A。发布 C 后恢复成功。Apollo 用 H2 预置两个命名空间的有效版本，验证真实读取、固定、恢复和 304。没有通过 Portal 在同一命名空间连续发布。网关的 Apollo 字符串策略解析另用 HTTP 测试服务验证。
- [验收脚本](../../scripts/m14-flow.py) 先写一笔合成订单。网关固定 1,200 ms 策略，查完订单并发布后等待 1.35 秒才启动消费者。Collector 文件中，HTTP 下有 RPC 和发布两条分支，共 8 个 span，逐个比对服务、父子 ID、状态和 JSON 日志。消费者在 HTTP 结束后执行。
- 第二笔请求关闭采样，导出为 0，仍有 8 条关联日志和对应操作指标。两次回执的大整数 ID 与定点金额一致，任务状态均为 `done`，消费组的 `XPENDING` 数为 0。停止前查询不存在的订单，收到 404，导出 5 个 span，SQL 操作成功，没有发布任务。
- 操作指标共 10 个固定角色，含 `other`，共 90 条时间序列。实测 9 个业务角色有计数。对导出和日志检查订单编号、金额、备注、令牌和 SQL 样本。生产环境的自定义字段仍需单独审查。

## 兼容性和限制

[公开 API](api.txt) 由 61 个包的 1,092 条声明增至 63 个包的 1,120 条，逐行检查 [新增 28 条](api-additions.txt)，未移除旧声明。该比较不保证所有行为兼容。[构建依赖清单](dependencies.csv) 记录 34 个外部模块和 44 份许可或声明文件。`hf` 仍只链接一个外部模块。未打新标签。

配置历史保存在进程内。测试覆盖单机回环、单节点服务和显式埋点。未测跨机一致回滚、鉴权续期、持续负载、Collector 长期存储或全量 PHP 互通。OTLP 仅导出追踪，指标由 Prometheus 文本接口提供，日志写入标准错误。

## 复测

在仓库根目录依次执行。先阅读 [数据服务配置](../../src/data/store.go)，仅对隔离、可丢弃的测试库运行 `make observe-live`。该命令会初始化数据库并写入 Redis。配置中心脚本使用 JDK 21，真实服务脚本会下载并校验锁定的 Linux amd64 归档。

~~~bash
make observe
make config-centers
make observe-live
python3 scripts/m14-records.py --check
bash scripts/check.sh
~~~

要重放 M13 升级，在包含基线提交的仓库中执行以下命令。

~~~bash
(
  set -e
  old=$(mktemp -d)
  trap 'rm -rf -- "$old"' EXIT
  git archive 8473a72f1967a1cf272d3aed8ccd44039a22fe91 | tar -x -C "$old"
  HF_UPGRADE_SOURCE="$old" HF_UPGRADE_FROM=M13 bash scripts/m7-release.sh
)
~~~

[Actions](../../.github/workflows/ci.yml) 常规任务检查源码、离线项目和归档。推送说明中的 `[m14-live]` 启动三种配置中心和真实链路验证，`[m14-preview]` 启动 M6 至 M13 升级复测与 CLI 预览构建。归档日志用于复核，服务测试会重新启动实例。
