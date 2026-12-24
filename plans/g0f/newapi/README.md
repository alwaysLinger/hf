# G0-F · New API 删除预填组

**只对比 HTTP 会漏掉本组 5 个存储故障。只查最后一张表也会漏掉中途删错、最终状态又相同的情况。** 这些故障均由实验注入。固定快照的原始处理器在给定业务条件下通过，未在该服务中确认新增上游缺陷。

## 来源与分组

使用 [New API v1.0.0-rc.53 的 Gin 控制器](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/controller/prefill_group.go#L78-L90) 和 [GORM 删除函数](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/prefill_group.go#L114-L116)。固定归档及源文件摘要见 [环境日志](../../../plans/g0f/newapi/raw/environment.txt)。删除函数返回 GORM Error，原样组中重复删除返回成功。把该行为作为本实验的兼容要求。

[方案](../../../src/archive/assessment/G0F/newapi/plan.json)、[业务预期](policy.md)、[HTTP](../../../src/archive/assessment/G0F/newapi/expect/http.json) 和 [数据库](../../../src/archive/assessment/G0F/newapi/expect/rows.json) 的 SHA-256 在执行本轮采集前写入 [摘要](../../../src/archive/assessment/G0F/newapi/preflight.sha256)。原样组、2 个允许变化和 9 个业务故障各执行相同的 5 次调用。两轮各 60 次，结果逐字节相同。两个轮次只计一份结果。日志中的 PASS 代表采集完成，业务判定另用预设规则。

| 组别 | 数量 | 观测 |
| --- | ---: | --- |
| 原样 | 1 | 非法 ID、关闭写连接、删除 1、重复删除 1、删除 2 都返回 HTTP 200。前两次 success 为 false，后三次为 true |
| 合法变化 | 2 | reorder 改变错误对象键序与快照行序。wording 使用批准的同义提示。前者应正常对齐，后者对逐值比较会构成差异 |
| 响应故障 | 4 | 连接关闭仍报成功、提示类别错误、状态码变化、重复删除报错。数据库都符合预期 |
| 存储故障 | 5 | 硬删除、软删除不生效、末次删错、先删错后收敛、关库失败时另一连接误删。HTTP 都符合预期 |

五步请求各自查询另一连接上按 ID 排序的可见记录和 Unscoped 物理记录。只取 ID，不比较时间戳和行内容。该口径不能发现名称、其他业务列、删除时间等未采集字段的漂移。使用本地 SQLite 文件，关闭写连接时独立读连接仍可用。各情形隔离数据文件、串行切换 model.DB。原生处理器按指定源文件编译，未运行鉴权和完整应用。路由变体在测试中代替某一个分支，或改变传入参数，其他调用沿用原处理器。存储变体在运行时通过 GORM 或 SQLite 执行。

## 哪些步骤有价值

- [hard_delete](../../../src/archive/assessment/G0F/newapi/cases/hard_delete/rows.json) 中可见 ID 始终正确，但物理 ID 由 1、2、3 减至 2、3。
- [wrong_target](../../../src/archive/assessment/G0F/newapi/cases/wrong_target/rows.json) 中最后剩 2，预期剩 3。每一步的可见、物理行数都相同。
- [converge](../../../src/archive/assessment/G0F/newapi/cases/converge/rows.json) 首次删错 2，第二次删除 1，第三次重复删除 2。首次和重复时可见 ID 分别为 1、3 与 3，预期均为 2、3。最后同样只剩 3。只核对末态会放行。
- [wording](../../../src/archive/assessment/G0F/newapi/cases/wording/http.json) 的参数错误改用中文表达，符合本实验预期。[wrong_message](../../../src/archive/assessment/G0F/newapi/cases/wrong_message/http.json) 把参数错误说成数据库关闭，业务含义已改变。整体忽略 message 会放过这个故障。

## 改动量与复核

- [capture.go.in](../../../src/archive/assessment/G0F/newapi/capture.go.in) 只负责记录 HTTP、用独立连接查询 ID、输出文件。两种快照比较与项目 Go 断言都使用这份采集。专用断言也可以直接写在测试里，本轮为了同一输入，保留了文件读取开销。
- [fixture.go.in](../../../src/archive/assessment/G0F/newapi/fixture.go.in) 准备数据、安排请求与生命周期。[inject.go.in](../../../src/archive/assessment/G0F/newapi/inject.go.in) 提供故障及允许变化。它们属于测试构造开销。[baseline.go](../../../src/archive/assessment/G0F/newapi/baseline.go) 仅依赖标准库，不读取预期文件或调用比较器。它在本组 9 个故障上均返回 1，3 组合格均返回 0。输入来自可信采集，未实现通用严格 JSON 解析。
- [verify.py](../../../src/archive/assessment/G0F/newapi/verify.py) 是离线归档核对脚本，不参与三种方法的竞争评分。它检查预设条件、样本摘要、两轮日志和关键存储结果。请从本目录执行。

~~~bash
python3 verify.py
out="$(mktemp -d)"
go build -buildvcs=false -o "$out/baseline" baseline.go
"$out/baseline" cases/original
"$out/baseline" cases/wording
"$out/baseline" cases/converge || test "$?" -eq 1
~~~

重采集依赖 Linux、Bash、Go 1.26.12、CGO、tar、sha256sum、diff 与归档依赖。空缓存需要网络。可用 S1_ARCHIVE 指向本地固定归档。run.sh 只操作临时解压目录，需传入全新输出路径。原有 cases 与 raw 保持不变。

~~~bash
work="$(mktemp -d)"
bash run.sh "$work/replay"
python3 verify.py "$work/replay"
diff -r cases "$work/replay/cases"
~~~
