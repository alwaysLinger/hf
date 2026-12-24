# M12 · 异步任务、消息与调度验收

[接入指南](../../docs/m12/README.md) · [108 组件矩阵](Hyperf_Go_M12_108组件迁移进度.csv) · [公开 API 清单](api.txt) · [新增项](api-additions.txt) · [M11 基线](../m11/README.md)

以 [M11 提交](https://github.com/huangdijia/hyperf-go/commit/5bbd6c92776a4540d685a890a27a590619a2146e) 为基线。新增 `src/queue/reliable`，受检包从 60 增至 61。公开声明和字段从 1,042 增至 1,080，新增 38 项，旧项移除 0 项。该统计不衡量业务语义或生产可用性。

## 双版本结果

| 范围 | Go 1.26.12 | Go 1.27.0 | 实际验证 |
| --- | --- | --- | --- |
| 配置、执行、调度与生成器 | [通过](core-go126.txt) | [通过](core-go127.txt) | 7 个顶层测试，覆盖错误配置、退出、共享注册表和生成失败回退 |
| Hyperf v3.2.9 | [通过](php-go126.txt) | [通过](php-go127.txt) | 实际调用 PHP 的 4 组重试策略、18 组 Crontab 解析样本 |
| 消息驱动 | [通过](brokers-go126.txt) | [通过](brokers-go127.txt) | Redis Streams、RabbitMQ 4.0.5、Kafka 3.9.1 各完成 6 次消息交付，业务回调各执行 4 次 |
| 故障与多实例 | [通过](live-go126.txt) | [通过](live-go127.txt) | 11 个顶层测试及 `shop` 跨进程演练，实际使用 MySQL 8.4.13、Redis 8.0.2 |
| 离线应用 | [通过](demo-go126.txt) | [通过](demo-go127.txt) | 每类生成两个模块。迁移目录后关闭模块代理编译，执行二进制、重复投递和死信写入失败检查 |
| M11 升级与回退 | [通过](upgrade-go126.txt) | [通过](upgrade-go127.txt) | 通过本地模块代理安装本阶段 `hf`，旧应用切换到当前模块后再恢复离线版，原清单逐字节一致 |

日志来自 Linux amd64。临时构建目录统一替换为 `<work>` 和 `<scaffold>`。矩阵更新 async-queue、redis、amqp、kafka、crontab、command、devtool、di 共 8 行，其余 100 行沿用历史记录。新增的公开能力直接进入主模块。离线示例内置通用 Worker，三个网络驱动单独进行真实协议验证。

## 关键故障与证据

| 故障或边界 | 观测与结论 |
| --- | --- |
| PHP 的 `maxAttempts` 与 Go `Attempts` 口径不同 | [PHP 脚本](../../src/queue/reliable/testdata/retry.php)验证最大重试数 4 对应总执行 5 次，间隔为 1、5、10、10 秒。空列表回退到每次 10 秒 |
| 发布端没有收到确认 | [受控驱动与真实 Redis](../../src/queue/reliable/live_test.go)模拟超时。凭据允许再次发送，消费者先于第二次发布确认完成，结果保留 `done` |
| 业务写入后进程退出 | [真实 Redis Streams 子进程](../../docs/m12/crash.md)退出时待确认数为 1。剩余一次机会时同一业务键执行两次、实际写入一次。预算耗尽时转死信，两组最终待确认数均为 0 |
| 旧凭据重投 | [三驱动实测](../../src/queue/reliable/transport_test.go)检查成功后再投和重放前旧代次。Redis 待确认数 0，RabbitMQ 待消费数 0，Kafka 下一提交位点 6 |
| 多实例调度 | [真实租约竞争](../../src/schedule/slot_live_test.go)中 16 个实例竞争一个时刻，仅一个执行。进程退出后租期失效，显式补跑同一时刻一次。夏令时回拨的两个实际时刻分别执行 |
| 订单缺失 | [应用演练](../../scripts/m12-flow.py)中任务失败 3 次后进入死信。通过真实 HTTP 补录订单，启动两个新工作进程后重放，代次 1 首次处理即成功。两调度进程只投递一次计数任务 |

## 复测与范围

在根目录使用两个 Go 版本分别执行。需要 Linux x86-64、C 编译器、Bash、Python 3 和已下载的项目依赖。网络复测应顺序运行以避免回环端口冲突。

~~~bash
make jobs
python3 scripts/m12-records.py --check
GOWORK=off go run ./src/internal/apicheck -check plans/m12/api.txt
bash scripts/check.sh
~~~

使用现有隔离 Hyperf 环境时设置 `HYPERF_PHP_HOME`。第一次安装需要不存在的新目录。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
make jobs-php
~~~

`make jobs-brokers` 使用[隔离驱动环境](../../docs/m12/drivers.md)。`make jobs-live` 使用 [CI](../../.github/workflows/ci.yml) 同规格的一次性 MySQL 13306、Redis 16379，初始化测试表并写合成订单。严禁连接真实业务库。回退需要仓库历史。

~~~bash
export HF_UPGRADE_SOURCE="$(mktemp -d)" HF_UPGRADE_FROM=M11
git archive 5bbd6c92776a4540d685a890a27a590619a2146e | tar -x -C "$HF_UPGRADE_SOURCE"
GOWORK=off go run ./src/internal/apicheck -root "$HF_UPGRADE_SOURCE" -check plans/m11/api.txt
bash scripts/m7-release.sh
~~~

CI 在双版本任务中执行离线应用检查，在数据任务中运行跨进程验证。提交消息里的 `[m12-live]` 启用 PHP 对照和三种真实消息驱动，`[m12-preview]` 启用 M6–M11 的升级回退与四平台 CLI 打包。未验证 Redis 故障切换、集群重平衡、端到端恰好一次或 PHP 直接解码 Go 消息。
