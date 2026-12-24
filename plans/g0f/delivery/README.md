# 事件与事务 · 最终状态能证明通知时机吗？

**两个过程可以留下相同的六张表，却只有一个遵守了“提交后才通知”。** 在独立的同终态实验中，只有取到回滚后的观察结果，才能从这两份过程记录区分正确和违规路径。业务若保留带有因果标识的历史日志，也可据此检查。

## 14 组计分实验

先冻结 [预期](criteria.md)、[分组](../../../src/archive/assessment/G0F/delivery/plan.json)、[命令顺序](../../../src/archive/assessment/G0F/delivery/sequences.json) 与 [预期记录](../../../src/archive/assessment/G0F/delivery/expect)，时间和摘要分别见 freeze.utc、freeze.sha256。所有故障由测试进程执行，包括漏写、重复写、写错 ID、提前提交与停止处理。故障位置在 [program.diff](../../../src/archive/assessment/G0F/delivery/program.diff)。未在结果文件里改出错误。

| 检查手段 | 9 个违规中识别 | 5 个合法中误判 | 新增或缺失的证据 |
| --- | ---: | ---: | --- |
| 只用 hfdiff drain | 3 | 0 | 发现未确认、目标事件无回执和领取数为零 |
| 只用终态 rows | 6 | 0 | 发现缺回执、漏效果、多效果、错误归属、孤立回执、漏索引 |
| 两个时点的 rows | 7 | 0 | 多识别事务回滚时已经通知 |
| drain 加终态 rows | 8 | 0 | 排空状态和实际效果可以互补 |
| drain 加两个时点的 rows | 9 | 0 | 组合后全部识别 |
| 项目手写 Go 断言 | 9 | 0 | 读取相同的两个文件，独立判断，不读取预期 |

**判断的增量来自采集内容。** drain 对每个目标事件检查已完成、领取至少一次、目标事件的回执数等于一。收据存在仍有可能通知漏发、重发或发给了别的对象。孤立回执不属于目标事件，所以目标事件的回执计数仍为一。本实验对 rows 另取全部回执 ID 和所有效果，保留同 ID 的重复行。每种方式的判定记录见 [checkpoints.json](../../../plans/g0f/delivery/raw/checkpoints.json)。同一问题可命中多项，按场景计一次。

正常对照有一次完成、提交前后退出重启、索引重试、接收事务回滚再投、确认前退出再投。实际领取次数为 1 至 3，已提交送达次数为 1 或 2。终态 rows 不要求固定次数，以免把重试本身报成错误。终态 rows 中的效果按业务 ID 与事件 ID 共同核对。回滚 rows 须为空，并检查送达明细为空。drain 的 done 和 attempts 直接来自发件箱，receipts 按接收库的实际事件 ID 计数。

[汇总](../../../src/archive/assessment/G0F/delivery/summary.json) 的 receipts 是全表回执数。orphan 场景下全表有两条，目标事件只有一条，数字不同有意保留。no-resume 在接收端提交后退出，若先恢复再检查，属于另一个成功对照 ack-retry。此行按“此刻能否声明已排空”计分。

## 同终态补充实验

在计分完成后另行冻结 [两条路径](../../../src/archive/assessment/G0F/delivery/witness/plan.json)，使用同一个测试二进制，未改变原有 14 组。每个步骤分别启动一个 Go 进程。见 [两轮全部表记录](../../../src/archive/assessment/G0F/delivery/witness/runs.json)。

| 步骤 | A 合法 | B 违规 |
| --- | --- | --- |
| 1 | 创建空库 | 创建空库 |
| 2 | 发送事务因约束回滚，接收方无记录 | 提前把通知写入接收库，发送事务再因约束回滚，效果已有一条 |
| 3 | 正式提交 | 用相同 ID 正式提交 |
| 4 | 领取后成功通知，发送方确认前退出 | 领取后索引失败 |
| 5 | 重投命中回执，确认 | 再次领取，命中提前写入的回执，确认 |

两个过程最终的 jobs、outbox、indexed、deliveries、receipts、effects 在本表结构中逐行逐列相同，领取 2 次、已提交送达 2 次、1 条回执、1 条效果、1 次确认。两条路径的最终业务结果也一致，但 B 的效果出现在第一次事务回滚之前。这组对照专门排除了只看最终送达次数就能定位错误的可能。结论限于这六张表的持久化字段，增加事件时间、业务版本或因果记录会改变可观察范围。

## 证据与边界

- 沿用 G0-E [独立应用](../../../src/archive/assessment/G0F/delivery/app/main.go) 的两个 SQLite 文件库、事务、接收端去重和退出码，移除无关的直接提交分支，添加受控故障。两库不共享事务，进程退出由 os.Exit 实现，跳过清理。每个案例都使用新的临时目录。
- [capture.py](../../../src/archive/assessment/G0F/delivery/capture.py) 负责采集及投影。每个进程结束后再用 Python SQLite 重连两个库、检查完整性与外键、读出原表。两轮计分各 63 个 Go 工作进程，首次与复验见 raw/first 和 raw/repeat。每步的退出码、输出、六表内容完全一致，PID 不参与对比。另有 20 个补充实验工作进程，不合入计分样本。
- [baseline.go](../../../src/archive/assessment/G0F/delivery/baseline.go) 是使用 Go 标准库的项目断言，只对已知结构的可信输入判分。退出码 0、1、2 依次代表满足要求、业务不符、无法按约定解析。未把它作为通用 JSON 验证器。[verify.py](../../../src/archive/assessment/G0F/delivery/verify.py) 用独立状态模型逐步核对原表、期望退出和最终判定，再比对导出的数据和手写 Go 判定。实验源文件摘要在 raw/initial.sha256。
- [checkpoints.py](../../../src/archive/assessment/G0F/delivery/checkpoints.py) 使用 G0-D 原版 hfdiff，检查相同资料减少一个采集时点的结果。终态 rows 是原数组中 case 为 end 的一条，其他字段均不改动。[witness.py](../../../src/archive/assessment/G0F/delivery/witness.py) 检查同终态反例。
- Linux amd64、Go 1.27.0、go-sqlite3 v1.14.32、SQLite 3.50.4。程序为串行单事件模型，通知效果由接收库的一条记录表示。未使用生产消息代理、外部通知接口、并发抢占或系统断电故障。故障率、人工工时和实际采用意愿无法由这些受控变体推断。

## 复核与重跑

在本目录离线核验现有证据，使用 Python 3 标准库，保持断言启用。

~~~bash
sha256sum -c freeze.sha256
sha256sum -c raw/initial.sha256
python3 -B verify.py
python3 -B checkpoints.py
python3 -B witness.py
~~~

完整复跑需要 Bash、Python 3、Go、CGO、C 编译器和 sha256sum。首次构建需获取已锁定的 SQLite 驱动，完整缓存可设 GOPROXY=off。输出目录均为临时副本，保留原始归档。

~~~bash
out="$(mktemp -d)"
export GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=1
bash run.sh "$out/score"
(cd ../hfdiff && go build -buildvcs=false -o "$out/hfdiff" .)
python3 -B checkpoints.py "$out/hfdiff" "$out/checkpoints.json" "$out/score"
cmp raw/checkpoints.json "$out/checkpoints.json"
(cd app && go build -buildvcs=false -mod=readonly -o "$out/probe" .)
python3 -B witness.py "$out/probe" "$out/witness.json"
~~~

用 `go build -buildvcs=false -o "$out/baseline" baseline.go` 可单独构建手写断言。将 `cases/clean` 或 `cases/rollback-leak` 作为唯一参数传入二进制。前者应通过，后者应返回 1。
