# M18 · 稳定性与故障恢复验收

2026-12-24。基于 [M17 固定提交](https://github.com/huangdijia/hyperf-go/commit/5a8268a2569234243a701451341819fa4625105d)。[部署指南](../../docs/m18/README.md) · [108 组件进度](Hyperf_Go_M18_108组件迁移进度.csv) · [性能数据](baseline.csv) · [公开 API](api.txt) · [变化](api-additions.txt) · [依赖](dependencies.csv)

## 五分钟持续运行

使用 Linux/amd64、Go 1.27.0、`GOMAXPROCS=4`，同一个应用进程执行 10 轮，每轮依次运行 1、16、64 个并发客户端，各 10 秒。[原始记录](soak-go127.txt) · [测试实现](../../src/internal/acceptance/soak_test.go)

| 指标 | 本次观察 |
| --- | --- |
| 正常请求 | 完成 6,906,051 个循环，每个循环经四个入口，共 27,624,204 次成功调用 |
| 故障注入 | 30 次 HTTP 500、30 次 422 均符合预期，非预期错误为 0 |
| 作用域 | 创建和释放均为 27,624,238 个，含 4 次预热与 30 次进入服务的 panic。422 在分配该测试依赖之前返回 |
| goroutine 与文件描述符 | 启动前分别为 2 和 6。30 个档次结束后均为 5 和 9，应用关闭后恢复为 2 和 6 |
| GC 后活跃堆 | 开始前 303,304 字节，运行中采样范围 457,472～824,376 字节，关闭后 661,760 字节，净增约 350 KiB |

退出时测试还检查独立后台任务已结束、管道两端已关闭、资源只释放一次。本次覆盖连续 300 秒，期间共享主机上还有其他验证活动。没有发现本场景下的资源收支失衡。不能据此排除数天后才出现的缓慢泄漏，堆量也不等同于进程全部内存。

## 短时性能基线

以下结果来自两次单独运行的非竞态测试。两个版本串行执行，每版三轮、每轮三个并发档，各档 4 秒。按总成功调用数除以实际测量秒数计算速率，HTTP P99 取三轮各自 P99 近似上界的中位数。完整的四类延迟见[复算表](baseline.csv)，原始分位与采样记录见下表。

| 并发客户端 | Go 1.26.12 合计调用/秒 | HTTP P99 毫秒 | Go 1.27.0 合计调用/秒 | HTTP P99 毫秒 |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 26,594 | 0.59 | 25,687 | 0.69 |
| 16 | 117,406 | 2.10 | 115,965 | 2.36 |
| 64 | 139,285 | 7.34 | 146,950 | 5.51 |

每个客户端串行发起一次回环 HTTP、一次进程内命令、一次进程内 RPC、一次内存队列处理。合计速率除以四才是单个入口在此混合负载下的完成速率。客户端与服务端共享 CPU，测量不含外部网络、数据库与 Broker。结果可作同机回归参照，不作为生产容量或版本快慢的结论。[测量方法](../../docs/m18/soak.md)

## 功能与故障验证

| 专项 | 断言 | Go 1.26.12 | Go 1.27.0 |
| --- | --- | --- | --- |
| 配置与停机 | 9 个顶层测试。覆盖挂载凭据、冲突、宽限时间、32 个并发摘流信号、升级连接与 panic、Goexit、监听器错误等 | [记录](core-go126.txt) | [记录](core-go127.txt) |
| 混合负载竞态 | 3 档共 12 秒，检查隔离、请求与资源收支 | [记录](race-go126.txt) | [记录](race-go127.txt) |
| 性能基线 | 9 档共 36 秒，每版由新进程独立测试 | [记录](bench-go126.txt) | [记录](bench-go127.txt) |
| 可靠队列 | 真实 Redis 8.0.2，Worker 处理时 SIGKILL，租约到期后第 2 次成功。文件写入故障跨重启保留计数，第 3 次失败进入死信。16 个并发重放只有 1 个成功 | [记录](queue-go126.txt) | [记录](queue-go127.txt) |
| 部署故障 | 独立部署包、MySQL 8.4.13 和带密码的临时 Redis 8.0.2。Redis 停机和恢复期间就绪探针 200 → 503 → 200，进程未重启。SIGTERM 后新业务请求返回 503、存活探针 200，最后退出码为 0 | [记录](deploy-go126.txt) | [记录](deploy-go127.txt) |
| API | 保留 M17 的 1,184 条记录，新增 10 条，共 1,194 条。对照 241 项旧类型约束 | [记录](api-go126.txt) | [记录](api-go127.txt) |
| 回滚 | M17 离线应用切到本地模块代理再回到旧版，核对清单和测试 | [记录](upgrade-go126.txt) | [记录](upgrade-go127.txt) |

[重建脚本](../../scripts/m18-records.py) 检查 15 份本地日志，复算各档成功总数、作用域、测量速率和分位顺序，并更新矩阵中相关的 15 行。临时路径替换为占位符。未改动的组件沿用原阶段证据。未引入新外部模块。本轮未复跑 PHP 差分、SQL Server 或业务流量。

## 回归与修复

[第一次云端联测](https://github.com/huangdijia/hyperf-go/actions/runs/51526447538/job/159242221714) 在 `TestBlockedRenewalCancelsHandler` 失败。专属流清理标志被附加到了全部 Redis 脚本调用，原故障注入器按四个参数匹配续租，未能拦截请求。日志为 `renewal was not intercepted`。该结果表明故障未能注入，无法据此判定消息已丢失。

修复将第五个参数限定在专属流的确认操作。续租和普通确认保留原参数。原测试与断言未改，已纳入 [M18 队列复测](../../scripts/m18-queue.sh)。上表两版队列日志均为修复后重跑。续租阻塞时，本地期限先取消处理器，驱动拒绝错误成功返回的确认，待确认消息仍为 1。专属组的正常确认和多组保留行为同时通过。

## 复测

仓库根目录，准备好本地模块缓存和指定 Go 工具链。两版分开执行。以下检查不会发布模块。

~~~bash
set -eu
export GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=4
base=$(mktemp -d)
trap 'rm -rf -- "$base"' EXIT
git archive 5a8268a2569234243a701451341819fa4625105d | tar -x -C "$base"
make stability
M18_SECONDS=4 M18_ROUNDS=3 bash scripts/m18-soak.sh
make soak
bash scripts/m18-api.sh "$base"
HF_UPGRADE_SOURCE="$base" HF_UPGRADE_FROM=M17 bash scripts/m7-release.sh
python3 scripts/m18-records.py --check
bash scripts/check.sh
~~~

`make stability-live` 仅用于可丢弃的本机 Redis 16379、MySQL 13306 和 `m3test` 测试库，会创建测试表、写入任务并终止脚本自己的测试进程。部署脚本还会在回环随机端口启动和关闭临时 Redis，优先使用 `redis-server`，缺失时在 Linux 上使用 Docker。`M18_IMAGE=1 bash scripts/m16-image.sh` 在同一只读镜像上追加挂载凭据与停机检查。

[工作流](../../.github/workflows/ci.yml) 的 `[m18-live]` 开启五分钟持续运行和数据故障验证，`[m18-preview]` 开启 M6 至 M17 的逐版回滚和四平台预览包。完整回归及容器结果见对应提交的 [Actions](https://github.com/huangdijia/hyperf-go/actions/workflows/ci.yml)。不创建正式版本。

可靠队列按 ID 和消息内容去重。确认状态之前进程可能退出，外部系统仍可能收到重复操作。需要使用业务键或事务保证幂等。Redis 持久化和主备切换、高可用部署以及线上 SLO 需要独立验证。
