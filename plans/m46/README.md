# M46 · MySQL 建连与 Redis 传输

[路线](../ROADMAP.md) · [M45](../m45/README.md) · [预案](protocol.md) · [历史复算](history.md) · [实测结果](results.md) · [15 个 P0](support.md) · [108 组件矩阵](Hyperf_Go_M46_108组件迁移进度.csv)

## 复测范围

框架候选固定在 [64343d42ab6d39fda28ddfbb2ad718ade1e48906](https://github.com/hyperf/hyperf-go/commit/64343d42ab6d39fda28ddfbb2ad718ade1e48906)。开测前以 [3ae612e](https://github.com/hyperf/hyperf-go/commit/3ae612e50693e4b9a5cd279ecdebc513623cd16c) 固定预案。只在测试应用改变空闲连接数，不更改框架、模块或生产默认值。

[M42](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48) 是本期开始时最近通过主线验收的提交。比对至上述候选，除测试夹具外的 src、go.mod 和 go.sum 一致。按用户指令并行推进，M43 至 M45 的交付提交仍需各自补验。[支持表](support.md)列出运行编号和尝试次数。此次新增的内容限于测试夹具、检查脚本、工作流和审计记录。

## 结论

**保留默认连接池，暂不具备稳定版发布条件。** 两版停机和常在线的 8 组合并比较、24 次单轮比较均未越过预定回退线。增大空闲连接池减少了建连，但停机末窗的两项改善都小于 10 ms，且每进程多保留 10 个连接。本次未复现 M45 的合并回退。主机块设备规格和观测方式有变化，尚不能认定历史回退已经修复。

六次真实停机，六次常在线。两版共 654,336 次 HTTP 请求、162,432 笔入账和 2,304 次预期的 503。拒绝只发生在停机窗的缓存和任务路径。逐窗核对 ID、收件、执行次数及确认进度，未见重复入账、遗漏或意外状态。退出时消费者、积压、在途和未释放作用域均归零。

| 停机组三轮合并 | Go 1.26.12 | Go 1.27.0 |
| --- | --- | --- |
| 默认池 stock 前窗 → 末窗 p99 | 51.816 → 37.511 ms | 41.435 → 44.650 ms |
| 仅增加空闲上限的 keep 前窗 → 末窗 p99 | 46.789 → 35.774 ms | 37.307 → 37.313 ms |
| 末窗 keep 相对 stock | −1.737 ms，−4.63% | −7.337 ms，−16.43% |
| 末窗发生建连的任务 stock → keep | 6,458 → 0 | 6,469 → 0 |
| 逐笔扣除建连后重排，stock 末窗减前窗 | −10.504 ms | +1.928 ms |

每格前、末各 9,720 笔。按最近秩取降序第 98 笔为 p99。单轮各 3,240 笔，取第 33 笔。合并须同时增加超过 10% 和 10 ms，单轮须同时超过 20% 和 20 ms。增加空闲连接数须两版末窗均改善超过 10% 和 10 ms 才继续评估。常在线、低并发、每轮 p95/p99 和按最慢 33 笔计算的同笔分段均值见[实测结果](results.md)。

### 默认池的建连开销

[复算 M45](history.md) 的 Go 1.26.12 停机组默认池 detail，按 ID 扣除该任务的建连时长再重排，合并 p99 增量从 26.980 ms 降到 11.519 ms。第 0 轮仍增加 86.088 ms。这只衡量排名对建连的敏感度，不会消除并发请求相互等待的影响。

- 本期默认池两版分别有 26,712 和 26,704 笔任务建连。新建连接的平均时长为 2.748 和 2.760 ms。最大一段均为首次读取至完整首包，均值 1.808 和 1.809 ms，约占三分之二。TCP 拨号两版均为 0.155 ms，认证分别为 0.741 和 0.753 ms。默认 DSN 的认证成功后未见额外的初始化写操作。等待首包也包括网络、调度和服务端等待，不能仅由该段推断 MySQL 内部原因。
- keep 在六轮所有在线窗口分别仅有 11 和 3 笔任务建连。普通数据库请求也会打开连接。两类请求共用的池在 stock 下分别因空闲上限关闭 47,171 和 47,144 个连接，keep 下均为零。每轮最后一次采样从 2 个空闲连接增加到 12 个，FD 峰值从 36 增至 46，协程峰值从 26 增至 36。GC 后堆对象净增范围分别为 −108 至 +135 和 −402 至 +219，均低于 1,024。两版 RSS 峰值为 16,276 和 16,632 KiB。最大迟发分别为 265 和 270 ms，无跨过 500 ms 的批次。

### Redis 执行前后与 TCP 队列

162,432 笔成功任务中，7 次完成调用超过 20 ms。2 次执行前最长，4 次执行后最长，另 1 次分段范围重叠，不能判定。没有一次可判为 Redis 执行本身最长。两版都观测到执行前后停顿，但未见同一版本、同一池在两轮停机后的末窗重复出现同一类慢调用。

- Go 1.26.12 第 0 轮停机前第 123 秒，stock 的 3 个分区有 21.178 ms 共同在途。业务 PING 同期为 6.972 ms，空闲 PING 为 4.237 ms，主机唤醒迟了 10.792 ms。三笔均没有队列采样与之相交。
- Go 1.27.0 第 2 轮恢复后，`c2-stock-0-post12-000244-11` 完成用时 25.982 ms，Redis 执行 0.052 ms，执行后至少 19.697 ms。同期业务 PING 为 8.885 ms，空闲 PING 为 0.476 ms，主机唤醒迟了 3.546 ms。双端队列仅有一次相交采样。
- 两版共 144,584 次双端队列采样，144,471 次完全落在采集窗口内。7 笔慢调用中只有 4 笔与采样相交，**没有一次双端采样完整落在慢调用内**。缺测不能按零字节处理。端口汇总含 PING 和 MONITOR，也无法识别单个请求或容器转发器内部积压。现有证据不足以把这 7 笔归因于 TCP 排队。

## 怎么测量和复算

Linux/amd64，cgroup v2 限 4 核、32 GiB，每个服务进程 GOMAXPROCS=2。MySQL 8.4.13 开启 binlog，binlog 和 redo 每次提交同步。Redis 8.0.6 开启 AOF everysec，另有同镜像的空闲实例。镜像摘要、资源上限及时间基准见每轮 run.json。M45 和本期的虚拟块设备逻辑和物理块大小分别为 512 和 4,096 字节，不能把跨期的绝对延迟差直接归给某个参数。

1. 通过[临时文件代理](../../scripts/m42-build.sh)安装候选的合成模块版本 `v0.1.0-m46.0`，无 replace。每版的两个进程使用同一份二进制，均关闭 Go 执行跟踪及 M44 详细时间线。只在[测试应用](../../src/fixtures/m46/connect.patch)内改变池 0 的 MaxIdleConns，MaxOpenConns 均为 0。每轮重建三个依赖实例及两个进程，每秒两批、先后交替，间隔目标 500 ms，保留迟发。Go 1.26.12 先测，Go 1.27.0 随后。每版 6 轮，每轮 608 秒，累计 60 分 48 秒。
2. [MySQL 夹具](../../src/fixtures/m46/connect.go.tmpl)按单调时钟测量 TCP 拨号、首次读到完整首包、首包到认证成功、认证后首次写到末次读写及剩余驱动耗时。只识别本机无 TLS、无压缩协议的包头和标志，不保存载荷。仅对收件任务拆分，建连和复用互斥。各段之和须等于原有的 Connect 时长。数据库连接池等待另按批核对。单独用会话时区设置验证初始化路径，另验分包、取消握手和 13 个并发持有连接归还后的空闲上限。
3. [Redis 采集](../../scripts/m45_redis.py)按消息 ID 对齐完成调用、MONITOR 和 SLOWLOG。沿用 [M45 时间界限](../m45/README.md#观测和校验方法)，把 MONITOR 时间戳视为执行区间内的一点。保留带符号的余量，两版各有 6 笔为负，最小分别为 −0.238 和 −0.449 ms。墙钟与单调时长差的绝对值加 2 μs 均未超过 1 ms。仅当某一段下界高于其余两段上界才判定该段最长。
4. 两路 PING 和主机唤醒目标间隔 20 ms。[双端队列](../../scripts/m46_queues.py)每 50 ms 采样一次，记录读表起止时间。按应用侧回环目标端口和 Redis 容器监听端口汇总已建立连接的发送、接收队列。区分没有覆盖、区间相交、完整落在调用内及完整落在某一分段下界内。另用[独立校准](../../scripts/m46-queues-test.py)暂停空白实例，核对排队的 PING 和未读的 PONG，检查采集异常退出后的清理。

### 离线复算

在仓库根目录使用 Python 3.10 及以上。两版的 [Go 1.26.12](evidence/go1.26.12/summary.json) 和 [Go 1.27.0](evidence/go1.27.0/summary.json) 摘要各包含 84 个输入文件的 SHA-256。复算会比对完整摘要和表格。只在新实测目录首次汇总时使用报告脚本的 `--write`。

~~~bash
export PYTHONDONTWRITEBYTECODE=1
python3 scripts/m46-history.py
python3 scripts/m46-records.py
python3 scripts/m45-redis-test.py
python3 scripts/m46-queues-test.py
for v in go1.26.12 go1.27.0; do
  python3 scripts/m46-report.py "plans/m46/evidence/$v"
done
python3 scripts/m46-tables.py
python3 scripts/check-layout.py
~~~

### 独立实测

使用具有完整 Git 历史、Go 模块缓存或可用代理、GNU patch、sha256sum 和 Docker 的隔离 Linux/amd64 主机。Redis 镜像需有 mawk，主机和容器能读取 TCP 表。正式测量另需上述 cgroup 配额及可读的 /sys/block/vda。每次使用工作区外的新输出目录。两个稳定版分开串行测量，避免同时运行其他负载。三版均跑带竞态检测的短测，RC1 不用于延迟判定。

~~~bash
export GOWORK=off GOTOOLCHAIN=local PYTHONDONTWRITEBYTECODE=1 GORACE=atexit_sleep_ms=0
go run ./src/cmd/hf check .
bash scripts/m43-contracts.sh
go test -race -count=1 ./src/cache ./src/database ./src/queue/...
bash scripts/m41-xack.sh
work=$(mktemp -d)
GOFLAGS=-race bash scripts/m46-soak.sh smoke "$work/smoke"
case "$(go env GOVERSION)" in
  go1.26.12|go1.27.0)
    bash scripts/check.sh
    bash scripts/m46-soak.sh full "$work/full" ;;
  go1.28rc1)
    for part in workspace core adapters release; do bash scripts/check.sh "$part"; done ;;
esac
~~~

## 稳定候选复审

按 [M35 五项标准](../m35/README.md#稳定版准入建议)复核上述候选。阶段验证与版本发行分开判断。

| 项目 | 证据 | 判定与范围 |
| --- | --- | --- |
| 范围与差异 | [支持表](support.md)和[矩阵](Hyperf_Go_M46_108组件迁移进度.csv) | 组合负载 8 项，静态复核 7 项，其余 93 项继承。完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2。PHP 3.2.9 的 108 个入口声明匹配，验证器 37/42 一致，五项已知差异仍在。未逐一实测所有承诺路径 |
| API 与安装 | [快照](../m41/api.txt)、[契约](../../scripts/m43-contracts.sh)、[独立安装](../../scripts/m42-build.sh) | 最低 Go 版本仍为 1.26.0。使用本地临时模块代理和独立应用验证安装。原包升级回退沿用 [M43](../m43/package/README.md)，尚无上一受支持的稳定版 |
| 故障 | [隔离回归](support.md#隔离回归)、[逐笔核对](../../scripts/m46-report.py) | 六项隔离回归通过，长测同库幂等路径零重复。未在本次长测中注入跨主机切换、外部副作用失败或数据库提交结果未知 |
| 稳定性 | [本期数据](results.md)、[历史复算](history.md) | 本期未越线。每轮重新启动，未验证同一进程连续运行一小时。历史回退受环境差异影响，慢调用缺少完整队列采样，仍需相同规格复测 |
| 分发 | [依赖许可](../m42/dependencies.csv)、[原包验证](../m43/package/README.md) | 历史证据。本期未扩展平台范围，尚缺可信稳定版来源及获准发行的产物。未打标签或发布版本 |

## 本地回归与交付核对

- Go 1.26.12、1.27.0 和 1.28rc1 均通过 hf check、缓存、数据库和队列包的竞态测试。每版比对 1,381 项公开声明及字段、271 项既有契约，7 个取消和释放用例均通过。
- [丢弃成功 XACK 回执](../../scripts/m41-xack.sh)在三版下各跑共享和独占两种模式，每种三轮，共 18 次。每次投递两次，执行业务、写入和收据各一次，待确认归零。
- 三版均通过 `bash scripts/m36-http.sh tmpfs` 的三轮写满测试，以及 `M18_RACE=1 bash scripts/m18-soak.sh` 混合请求隔离。每版 `bash scripts/m19-audit.sh` 回放 72 项通过、27 项按条件跳过。另行实测的[六项隔离用例](support.md#隔离回归)分开记录。
- 三版均通过 [M46 竞态短测](../../scripts/m46-soak.sh)。每版 2 轮，2,560 次请求、544 笔入账、192 次预期拒绝。四个 MySQL 校准用例、32 次 Redis 完成命令和双端队列校准通过。三版都在容器端观察到 14 字节请求，在应用端观察到 7 字节未读回复。每版另行拒收 [81 份损坏记录](../../scripts/m46-negative.py)，核对时钟、分位数、堆对象和采样边界。
- 以 Go 1.26.12 和 `GOFLAGS=-race` 分别复跑 `scripts/m42-soak.sh`、`scripts/m43-soak.sh`、后者追加 `--transport`、`scripts/m44-soak.sh` 和 `scripts/m45-soak.sh`。各自使用 smoke 和新的绝对输出路径。按原判据分别核对 3,520、8,064、384、7,680 和 2,560 次请求，检查共用构建及采集逻辑。
- Go 1.26.12、1.27.0 分别完整通过 `bash scripts/check.sh`，含 9 个模块的工作区、核心、适配器、归档、生成应用和固定版本安装。release 子命令仅用临时目录和本地代理。
- Go 1.28rc1 分别通过 workspace、core、adapters 和 release。用 [modproxy](../../src/internal/modproxy/main.go) 检查本期本地合成包，解压后约 447 MiB，约 444 MiB 来自 plans。现有包通过 x/mod 校验。继续增加大型证据前需复核 500 MiB 的模块包上限，同时保留逐笔复算能力。

[工作流](../../.github/workflows/ci.yml)选用 `[m20-live] [m41-live] [m42-live] [m43-live] [m44-live] [m45-live] [m46-live]`。交付 SHA 应核对 25 项，包括归档、数据、GTID、PHP，三版 Go 常规检查及 M41 至 M46 各三版专项。各期按原提交的 [Actions 日志](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml)单独验收。计费拦截、未选、跳过或缺项均不计为通过。

后续建议在同一存储规格上交错复测 M45 默认池和本期默认池，先校准额外观测的开销。对 20 至 30 ms 的完成停顿，优先试验更短的按连接观测区间并记录覆盖率，再判断请求发送、执行或回程是否有重复瓶颈。
