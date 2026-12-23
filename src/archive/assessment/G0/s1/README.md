# S1 · New API 渠道优先级调整

[New API v1.0.0-rc.53](https://github.com/QuantumNous/new-api/tree/v1.0.0-rc.53) 的 [ReorderChannelPriority](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/channel_priority.go) 修改渠道与路由副本。成功且未预览时函数还会[提交本地同步任务](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/system_sync_task.go)。同步任务为提交后的尽力写入。测试仅要求任务表健康时写入一条记录，不承诺业务提交和同步任务具有共同事务或外部通知送达保证。

## 复跑

在本目录使用 Python 3.10+，Go 1.26.12、预先缓存的上游模块和完整的可信源码副本运行。复跑脚本关闭 Go 代理和工作区模式，清除测试数据库连接变量，不启动应用，不发送消息。若使用较低版本 Go 引导已安装的工具链，设置环境变量 GOTOOLCHAIN=go1.26.12。建立本地模块缓存可能需要单独访问 Go 模块源。结果目录必须尚不存在且在源码目录之外。

~~~bash
python3 replay.py /path/to/new-api-1.0.0-rc.53 --count 3 --out results-s1
~~~

先运行上游 [TestChannelPriorityPlan 与 TestChannelPriorityDatabaseMatrix](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/channel_priority_test.go)，仅 SQLite 可运行。随后向一次性副本加入 g0_s1_test.go 运行 TestG0S1。已有测试在 SQLite 下仅允许一个连接，故意误传连接时可能出现等待。运行超时、构建失败与可定位的断言错误需分开判断。summary.json 的计时含构建，不能代替人力。原版及人为变体均可使用此脚本，变体验证失败时返回非零是预期现象。

## 独立的业务预期

使用同一服务原有 GORM 和 SQLite 驱动，临时文件数据库、WAL、最多 2 条连接，每条连接设置 75 毫秒锁等待。直接经 database/sql 读取完整渠道键与优先级、两组路由键与优先级、本地待同步任务数。本地数据均为合成，未读取用户记录。输入为渠道 1、2、3，初始优先级 100、80、0。将渠道 3 移至渠道 2 之前，预期中间值为 90，另两个渠道及关联副本均不变。

| 用例 | 预期结果 | 渠道 3 的优先级 / 两个路由副本 | 本地同步任务总数 |
| --- | --- | --- | ---: |
| preview | 预览显示调整、未写入 | 0 / 0、0 | 0 |
| apply | 成功、更新两表 | 90 / 90、90 | 1 |
| replay | 重提同一旧修订号，返回版本冲突 | 90 / 90、90 | 1 |
| callback_failure | 写入第二表前回调注入故障，原错误返回 | 0 / 0、0 | 0 |
| trigger_failure | SQLite 触发器中止第二表更新，原错误可识别 | 0 / 0、0 | 0 |

每次重复创建四个独立数据库。重放使用首次提交的数据库，若首次提交本身失败，重放标记为未执行。后两项检验了同一条业务写入的两种故障，统计时不能按告警或运行次数重复计算维护错误。即使两表最终值相同，锁冲突替代预期注入故障时测试仍会失败。observed.jsonl 每行保留预期、实测状态及错误类别。

上游的数据库矩阵在带前缀的临时库内只迁移 Channel 与 Ability。若日志出现缺少同步任务表的非致命消息，应结合测试夹具审查，不据此认定为业务缺陷。独立测试创建 SystemTask 表并对账。未测试 MySQL、PostgreSQL、跨节点刷新及真实外部通知。

## 实际运行记录

reference 目录为原版按上述方式重复 3 次的输出。Go 1.26.12、Linux amd64、SQLite 3.50.4。上游计划测试和 SQLite 矩阵均通过。上游矩阵每次在夹具内记录 6 条同步任务缺表日志，3 次共 18 条。新增 5 项业务预期各重复 3 次，15 条均符合预期。两种强制失败各触发指定错误，原始 3 条渠道及 6 条路由均未变，未增加待同步任务。重复次数不代表独立样本数。日志归档时去掉了终端颜色，临时源码根路径标记为 `<S1>`。目录内的 summary.json 保存生产函数文件与测试文件的 SHA-256 摘要。
