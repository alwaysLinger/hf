> **仓库精简版**　保留压测汇总、资源采样、校验清单和全部复跑代码。90 份逐请求 CSV 压缩记录未纳入仓库，下文涉及 `tools/summary.py` 的原样本复算须使用完整验证包。可独立校验本目录 `SHA256SUMS` 和 `results/runtime.sha256`，也可运行 `bash tools/replay.sh bench` 采集新数据。`SHA256SUMS.full` 记录完整包的原始摘要。

# Hyperf × Go 第二轮验证包

本目录包含合成的房源咨询原型、独立反例及 54 次压测的原始观测。先阅读同目录的第二轮原型验证报告。离线 HTML 可切换压测场景和 P99 参考线。CSV 各列的量纲与口径见下文。所有任务均在本机运行。不要将实验的提交与消费端点对外开放。

## 1. 无需下载依赖的复核

Linux、Python 3.11 以上、sha256sum、cmp 即可。进入解压后的根目录执行，不要启用 Python 的 -O 选项。

~~~bash
sha256sum -c SHA256SUMS
sha256sum -c results/runtime.sha256
checkdir="$(mktemp -d)"
python3 -B tools/summary.py --out "$checkdir"
cmp results/summary.csv "$checkdir/summary.csv"
cmp results/verified.json "$checkdir/verified.json"
~~~

原样本应得到 54 次测量、702607 个操作、184953 笔本地通知、0 个错误。复算核对每笔状态、数量、延迟分位、ID、积压及尝试次数。CPU 与 RSS 读自每轮 runs.csv，脚本检查采样进程数。原始资源样本未单列计时前后两次读数和准确窗口起点，无法逐 tick 独立还原 CPU 和 RSS 汇总。要重新采集资源数据，使用下方 bench 模式。

## 2. 从代码复跑

环境为 Linux x86-64，至少两个可用逻辑核、Bash、taskset、Python 3.12、Go 1.25.5、CGO、gcc、curl、tar、xz、gzip、CA 证书。Redis 探针另需 redis-server，本轮版本为 7.2.7。若未在 PATH，可把 REDIS_SERVER 设为其绝对路径。下载依赖需要连接 Go 模块源、GitHub 和 Composer。安装目录和所有复跑结果放在新建的临时副本中，脚本结束时打印位置。选下列一个入口即可。

~~~bash
# 仅 Go 服务、生成器、故障用例、工程回放、两组 Go HTTP 黑盒
bash tools/replay.sh go

# 加入 PHP 真实探针、三组 HTTP、兼容补丁和独立消费者，检测到 Redis 时加入队列探针
bash tools/replay.sh

# 再加原始 36 次及追加 18 次压测和复算，运行需数分钟
bash tools/replay.sh bench
~~~

若 HYPERF_PHP_HOME 未设置，后两种入口会运行 php/setup.sh 安装固定版本的 PHP 环境和应用。复用时仅指向使用本包源码安装的环境。没有 redis-server 时脚本会明确提示跳过，请勿将其计为 Redis 验收通过。旧队列探针在本机临时端口创建独立 Redis，自行生成密码，不访问已有实例。所有数据库是临时测试文件。故障测试仅终止脚本创建的测试子进程。压测时避免其他任务占用同一台主机。

手工运行 Go 版的 HTTP 服务时，可用下列方式在回环地址测试。可分别尝试 MODE=manual 与 MODE=generated。样例会持续运行至收到停止信号。

~~~bash
mkdir -p bin
go build -o bin/server ./cmd/server
MODE=manual PORT=19502 DB_PATH="$(mktemp -d)/example.db" bin/server
~~~

另开终端执行。再次提交相同键，应返回 created 为 false。

~~~bash
curl -sS http://127.0.0.1:19502/ping
curl -sS -H 'Content-Type: application/json' -d '{"tenant":"A","id":"1"}' http://127.0.0.1:19502/submit
curl -sS -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:19502/consume
~~~

## 3. 文件定位

| 位置 | 内容 |
| --- | --- |
| php/README.md | 安装、固定组件和探针覆盖。php/setup.sh 从四份校验过的官方归档与锁文件建立运行环境 |
| cmd/hfgen/README.md | 同包声明、生成和严格检查。只在实验中排除 manual.go 以维持手写对照 |
| lead/README.md | 核心、发件箱、租约、事务、信号和测试约束。SQL 与 php/sql 对齐 |
| cmd/server、cmd/load | GoFrame HTTP 入口和真实回环压测客户端 |
| acceptance、tools/trace.php | Go 身份、回包超时实验与 PHP 并发追踪隔离 |
| tools/contracts.py、compat.py、strict.py | 基线断言、独立临时补丁、严格检查仍漏审计的运行时反例及修复 |
| tools/poll.py、queue | 消费进程离线与恢复。另用真实 Redis 和原 Hyperf RedisDriver 检查字节与领取行为 |
| results/dx.md、tools/dx.py | 4 项任务的手写差异、编译与故障回放。计时不包含人工排错 |
| results/verification.log、hfgen.log、lead-*.log | 测试、编译和检查记录。带 negative 的用例预期应被拒绝，反例通过表示观察到已知偏差 |
| results/bench、results/extended | 基础 3 秒和追加 8 秒观测，分别有环境、逐轮数据、每笔客户端样本、数据库与资源原始记录 |
| results/verified.json、summary.csv | 54 个复核后的逐轮记录、18 个条件组合的中位数与范围 |
| results/online-docs.csv、go-build.txt、runtime.sha256 | 固定版本线上文档字节对照、编译依赖、运行源码清单 |

## 4. 数字如何解释

- A、B、C 对应 php、manual、generated。每个实验条件重启进程并重建临时数据库，共 3 轮。每轮预热 600 ms。target 为 0 代表 4 个并发工作协程闭环请求，否则按目标速率发起。固定负载压测端大幅延迟时会追赶预设时刻。
- 单笔咨询包含 /submit 和 /consume 两个请求。归属于每笔的通知时刻另按 m 前缀 ID 与数据库对齐。raw 中 csv.gz 以微秒记录，resources.csv 中 RSS 与 PSS 为 KiB。预热的 w 前缀记录不计入结果。
- 吞吐用成功操作数除以实际测量秒数。响应分位取从小到大第 ceil(N×百分位) 个样本，主 P99 不计客户端发起滞后。计划时点 P99 先对每笔累加滞后再计算分位。通知计至本地插入前，未含外部通知商回执。
- CSV 按列分别取三轮中位数，明确标出合计与极值的列除外。双时限为提交 10 ms 和通知 20 ms。整轮另检查两项 P99、错误率不高于 0.1% 和末尾待确认为 0。空白列为轻量请求不适用。HTML 调整参考线只影响整轮判定。
- 运行环境为 Debian 13.7、Linux x86-64、Xeon Platinum 8573C、Python 3.12.16、gcc 14.2、Go 1.25.5，PHP 8.4.27、Swoole 6.3.2 和 Redis 7.2.7。PHP 与 Go SQLite 分别为 3.43.2 和 3.50.4。软件包没有附带可执行文件、下载缓存、第三方依赖或凭据。
- results/bench/sources-start.txt 是首次压测前的历史快照，保留了两个未随包提供的二进制哈希和一份后来补充过的 core_test.go 哈希。打包前比对时两份可执行文件与所有列入的业务源码都保持一致。复核当前源码请使用 results/runtime.sha256 和 SHA256SUMS。
