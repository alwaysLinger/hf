# M45 · 独立复测 Redis 恢复后的尾延迟

[路线](../ROADMAP.md) · [M44](../m44/README.md) · [预案](protocol.md) · [历史复算](history.md) · [本期实测](results.md) · [15 个 P0](support.md) · [108 组件矩阵](Hyperf_Go_M45_108组件迁移进度.csv)

## 结论

**暂不具备稳定版发布条件。** Go 1.27.0 未重复出现上期第 5 轮两种池和两个进程同时越线的现象。Go 1.26.12 的默认池 detail 在停机组三轮合并后 p99 增加 26.980 ms（13.94%），常在线组也出现回退。保持现有持久化、确认和同库幂等语义，暂不调整连接池或生产默认值。

按用户指令与 M43、M44 的 GitHub 验收并行。起点和独立应用安装的框架候选为 [339ebe819019cee9c9be518d11b87c1e6236a6e0](https://github.com/hyperf/hyperf-go/commit/339ebe819019cee9c9be518d11b87c1e6236a6e0)。与最近通过主线验收的 [M42](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48) 核对框架源码与模块依赖，无差异。本期开始时上两期的计费限制和各自的运行链接见[基线记录](support.md)。先以 [b3cbd37](https://github.com/hyperf/hyperf-go/commit/b3cbd37de61c0c496ea10bf483894e8869ee2d03) 固定预案，本期仅更新测试夹具、检查脚本、工作流和审计记录。

## 复测结果

每版六次独立启动，每次重建 MySQL、业务 Redis、空闲 Redis 和两个应用进程。Go 1.27.0 先行，Go 1.26.12 随后。各版三次真实停机，三次常在线。每轮 608 秒，每版 3,648 秒。两版共 654,336 次 HTTP、162,432 笔入账、2,304 次预期的 503。逐窗按 ID 核对，未见重复入账、遗漏、额外拒绝和未排空的消费者或请求。每版 81,216 条客户端与服务端完成记录、40,608 条 detail 时间线。下表按[固定判据](protocol.md)复算。

| 场景 | Go 1.27.0 | Go 1.26.12 |
| --- | --- | --- |
| 停机后 p99 合并越线 | 0/4 | 1/4，默认池 detail |
| 停机单轮越线 | 1/12，第 1 轮默认池 detail | 3/12，第 0 轮两种池的 plain 和默认池 detail |
| 常在线 p99 合并越线 | 1/4，默认池 plain | 2/4，默认池 plain、detail |
| 常在线单轮越线 | 2/12 | 6/12，默认池两个进程都在第 2、5 轮越线 |
| 停机同配置至少两次单轮越线 | 0/4 | 0/4 |
| 前窗末至末窗末 GC 后堆对象净增范围 | −147 至 +46 | −168 至 +66 |
| RSS / 协程 / FD 采样峰值 | 16,616 KiB / 33 / 43 | 16,380 KiB / 33 / 43 |
| 批次迟发至少 500 ms | 1 批，最长 710 ms | 2 批，最长 748 ms |

### 上期两处异常是否重复

- [M44 历史数据](history.md)中，Go 1.27.0 第 5 轮的四项 p99 都越线，逐笔扣除收件和分区等待后仍各增加 27.273 至 41.301 ms。本次第 5 轮四项均下降，8/8 池 plain 从 352.800 降到 197.271 ms。该池两侧最慢 17 笔中，事务体均值仍增加 22.146 ms，提交均值减少 313.804 ms，Begin 前减少 81.818 ms。相应慢批的池等待累计减少 1,340.813 ms。同轮的默认池 plain 虽然 p99 降低 35.057 ms，最慢 17 笔的平均耗时却增加 126.920 ms。前窗本身有慢批，不能据此宣称问题已修复。
- 本次 Go 1.27.0 唯一的停机单轮越线在第 1 轮默认池 detail，p99 增加 64.373 ms。两侧慢请求的收件均值增加 48.528 ms，其中建连增加 13.471 ms，事务体增加 24.994 ms。后者包含业务写操作增量 22.276 ms。慢批中未记录连接池等待。完成命令均值仅增加 0.783 ms。
- 上期 Go 1.26.12 第 3 轮默认池 detail 的 10 个分区共同等待完成命令至少 176.254 ms。本次同一轮号和配置的 p99 从 187.168 降至 135.217 ms。三次停机合并后却从 193.536 升到 220.516 ms，末窗最慢的 49 笔全部出自第 0 轮。两侧各去掉第 0 轮重新排序，增量变为 −64.332 ms。去掉第 3 或第 4 轮分别为 +46.721 和 +55.055 ms。保留全量判定，去掉单轮仅检查结果对轮次的敏感度。
- 第 0 轮该组 p99 增加 106.360 ms，末窗第 97 秒有 11 笔进入最慢 17 笔。两侧最慢 17 笔均没有超过 20 ms 的完成命令。分区等待和收件均值分别增加 32.459 和 93.894 ms。收件内建连增加 43.349 ms，事务体和提交分别增加 22.119 和 23.685 ms。慢批中连接池等待次数均为零。建连和等池内连接需要分开看。

### Redis 执行区间

在两版全部成功请求中，302 次完成调用超过 20 ms。按[分段界限](../../scripts/m45-report.py)核对，155 次执行前最长，121 次执行后最长，13 次执行本身最长，另 13 次无法区分。停机组 27 批、常在线组 35 批有至少两个分区的慢完成调用重叠 5 ms 以上。最长共同在途 52.433 ms，出现在 Go 1.26.12 第 4 轮的停机**前**。业务 Redis 的独立 PING 有 300 笔慢调用得到采样覆盖，其中 291 笔有超过 5 ms 的往返。空闲 Redis 对应 300 笔中有 247 笔，主机唤醒 302 笔中有 141 笔。观测存在重叠。

- Go 1.26.12 第 0 轮恢复初期的 `c0-plain-8-post4-000032-02` 耗时 126.967 ms，Redis 执行 0.340 ms，执行前至少 125.915 ms。业务 Redis 的 PING 同期达到 121.243 ms，空闲服务仅 1.495 ms，唤醒延迟 2.052 ms。可定位到执行前的一段等待，仍无法区分转发、连接、服务端排队或其他开销。
- Go 1.27.0 第 5 轮前窗的 `c5-plain-0-pre12-000217-04` 所在批次有 8 个分区共同在途 32.302 ms。该笔完成耗时 38.928 ms，其中执行后至少 33.187 ms，两个 PING 和唤醒延迟均超过 14 ms。另有执行本身较长的记录，如 Go 1.26.12 的 `c3-plain-0-pre12-000029-06` 耗时 23.864 ms，执行 19.435 ms。共享主机上的探针有自身调度和采样开销，不能由这些时间重叠证明因果。

## 观测和校验方法

使用 Linux/x86_64，cgroup 上限 4 核、32 GiB，应用 GOMAXPROCS=2。MySQL 8.4.13 启用 binlog，binlog 和 redo 逐次同步。Redis 8.0.6 启用 AOF everysec，另起同镜像空闲实例。完整的镜像摘要和时钟参数见每轮 `run.json`。由本地临时模块代理安装框架，不含 replace，两个进程使用同一二进制和配置，均关闭 Go 执行跟踪，detail 保留 16 段命令时间线。两进程及两项 Redis 观测都有开销，绝对延迟不能直接与 M44 或线上服务比较。

1. 从 [M44 构建入口](../../scripts/m44-build.sh)选择 `--m45`。按[插入点](../../src/fixtures/m45/observe.patch)在临时服务中记录同一请求的建连、重置、Begin、事务体和 Commit。四段以 [Inbox](../../src/queue/outbox/inbox.go) 中参数化操作的驱动预处理开始为界，末段到进入 Commit 为止。各段包含预处理、执行和下次标记前的程序开销。Begin 前的其余时间包含编码和可能的取连接等待。整批按池核对累计等待次数和时间，不向单笔分摊。
2. [采集器](../../scripts/m45_redis.py)仅用于本机临时实例。以批次标记、ID、脚本、分区、客户端和顺序配对 MONITOR 与 SLOWLOG。批间重置慢日志，退出恢复参数，不保存命令参数。空闲和业务 PING 各用独立连接，与唤醒延迟一起按 10 ms 目标间隔记录。仅对相交区间取样，缺测单列。受控 EVAL 校准的 MONITOR 比命令时间晚 1 μs，两次内部调用间隔 18,527 μs，SLOWLOG 为 18,661 μs。另验 32 次真实完成命令。
3. 首次复算把 MONITOR 当作执行起点。Redis 8.0.6 的 [call](https://github.com/redis/redis/blob/f49e5cb2b161418f92f2095c532b85ad24d80819/src/server.c#L3668-L3697) 在进入命令前计时，[evalShaCommand](https://github.com/redis/redis/blob/f49e5cb2b161418f92f2095c532b85ad24d80819/src/eval.c#L647-L660) 内部调用[写入 MONITOR 的函数](https://github.com/redis/redis/blob/f49e5cb2b161418f92f2095c532b85ad24d80819/src/replication.c#L632-L649)。时间戳落在执行区间内部。设客户端墙钟区间为 [0,T]，MONITOR 偏移为 M，执行时长为 D，执行起点的名义范围为 [max(0,M−D), min(M,T−D)]。由此求执行前后的范围，再按墙钟与单调时长差的绝对值加 2 μs 向两侧扩展。仅当一段的下界大于其他两段的上界时才归为该段最长。扩大值超过 1 ms 不作该项归因。
4. 保留带符号的余量 T−M−D。两版各有 12、18 笔为负，最小为 −2.558、−3.985 ms，均短于 20 ms。所有 MONITOR 时点均落在客户端区间内，执行时长均小于客户端总时长。Go 1.26.12 的 `c5-plain-8-post12-000008-11` 墙钟和单调时长差 1.208 ms，另列为时钟不确定。两种情况都保留 ID 和原值，不删样本或修改 p99 判据。客户端总耗时用单调时钟，末窗按线程和秒对齐核对。上期未采集的服务端时间不可追补。

## 稳定版复审

按 [M35 五项建议](../m35/README.md#稳定版准入建议)复审上述框架候选。本期没有改动框架、模块、公开 API 或安装模板。阶段 CI 以各自交付 SHA 为准。

| 项目 | 证据 | 结论与范围 |
| --- | --- | --- |
| 范围与差异 | [支持表](support.md)、[矩阵](Hyperf_Go_M45_108组件迁移进度.csv) | 组合负载 8 项、静态复核 7 项、沿用 93 项。完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。PHP 3.2.9 的 108 个入口匹配，验证器 42 例中 37 例一致，另 5 项差异仍在。没有覆盖全部承诺路径 |
| API 与安装 | [公开快照](../m41/api.txt)、[契约检查](../../scripts/m43-contracts.sh)、[独立构建](../../scripts/m42-build.sh) | 三版各核对 1,381 项声明及字段、271 项基线契约和 7 个竞态用例。Go 最低版本仍为 1.26.0。原包升级与回退沿用 [M43](../m43/package/README.md) 的记录，尚无上一受支持的稳定版 |
| 故障 | [逐笔对账](../../scripts/m45-report.py)、[隔离回归](support.md#隔离回归)、[成功后丢回执](../../scripts/m41-xack.sh) | 6 次停机后的同库幂等路径无重复。三版共 18 次丢弃成功 XACK 回执，每次投递两次、业务执行一次、写入及收据各一条，待确认归零。外部副作用和跨主机切换未纳入长测 |
| 稳定性 | [资源与延迟](results.md)、[历史差异](history.md) | **阻塞**。三轮合并后仍有一项停机回退，常在线另有三项回退。每版累计 60 分 48 秒，每次重建实例，不能证明单进程连续运行一小时的资源表现 |
| 分发 | [原包校验](../m43/package/README.md)、[许可](../m42/dependencies.csv) | **阻塞**。本次只用本地临时代理与合成版本做独立验证。没有受信任的稳定发行来源，也没有新增平台验证或发行授权 |

## 复算和复测

仓库根目录执行。离线使用 Python 3.10 及以上。先核对预案、测试输入、原始记录和摘要，再核对表格。两个版本的 `summary.json` 分别记录 69 个输入的摘要。使用 `--write` 时只对新的实测目录生成摘要。

~~~bash
export PYTHONDONTWRITEBYTECODE=1
python3 scripts/m45-history.py
python3 scripts/m45-records.py
python3 scripts/m45-redis-test.py
for v in go1.27.0 go1.26.12; do
  python3 scripts/m45-report.py "plans/m45/evidence/$v"
done
python3 scripts/m45-tables.py
python3 scripts/check-layout.py
~~~

实测需要完整 Git 历史、Docker、GNU patch、sha256sum、可用的 Go 模块与上述资源配额。只在授权的 Linux/amd64 隔离主机执行，完整测试另需 cgroup v2 和可读的 `/sys/block/vda`。分别切换 Go 1.26.12、1.27.0 和 1.28rc1。短测的两轮每窗各 4 秒。全量回归和正式测量用两个稳定版，正式测量按 1.27.0、1.26.12 顺序串行执行，期间避免其他负载。每次使用工作区外的新目录。

~~~bash
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
go run ./src/cmd/hf check .
bash scripts/m43-contracts.sh
go test -race -count=1 ./src/cache ./src/database ./src/queue/...
bash scripts/m41-xack.sh
work=$(mktemp -d)
GOFLAGS=-race bash scripts/m45-soak.sh smoke "$work/smoke"
case "$(go env GOVERSION)" in
  go1.27.0|go1.26.12)
    bash scripts/check.sh
    bash scripts/m45-soak.sh full "$work/full" ;;
esac
~~~

## 本地回归与交付核对

- Go 1.26.12 和 1.27.0 分别完整通过 `bash scripts/check.sh`，包括工作区、核心、适配器、归档、生成项目及固定模块安装。Go 1.28rc1 分别通过 `workspace`、`core`、`adapters` 和 `release`。其中 `release` 只在临时目录和本地代理演练安装。
- 三版均通过上述 CLI、契约、相关包竞态、XACK 和 M45 短测。每版短测 2,560 次请求、544 笔入账、192 次预期拒绝、272 条详细时间线。[55 份破损记录](../../scripts/m45-negative.py)均按预期拒收，并核对分位阈值、堆增长、时钟和采样交集边界。
- 三版均通过 `bash scripts/m36-http.sh tmpfs` 的三轮写满测试和 `M18_RACE=1 bash scripts/m18-soak.sh` 的混合请求隔离检查。`bash scripts/m19-audit.sh` 每版回放 72 项通过、27 项按条件跳过。真实依赖另按[六个隔离用例](support.md#隔离回归)核查。
- 在 Go 1.26.12 和 `GOFLAGS=-race` 下，分别以 `smoke` 和各自新的绝对输出路径复跑 `scripts/m42-soak.sh`、`scripts/m43-soak.sh`、后者追加 `--transport`、`scripts/m44-soak.sh`。四次分别为 3,520、8,064、384、7,680 次请求。共享构建和采集逻辑按各自原判据通过。以上只计为本地验证。

[工作流](../../.github/workflows/ci.yml)使用 `[m20-live] [m41-live] [m42-live] [m43-live] [m44-live] [m45-live]`。交付 SHA 应核对归档、数据、GTID、PHP 四项，加三版 Go 常规回归和 M41 至 M45 专项共 22 项。以该 SHA 的 [Actions 日志](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml)为准。前两期分别按其原始 SHA 核对。未选、跳过、未启动和缺项不得计入通过。

后续建议先复测默认池的建连开销，区分 TCP 建连、握手和会话初始化，并保留空闲 Redis、常在线窗口和持久化设置。另在应用与 Redis 两端同步采样转发队列，验证执行前后停顿能否重复。此次未启动后续阶段。
