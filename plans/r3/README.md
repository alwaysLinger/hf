# Hyperf Go 第三轮｜复算与验证

先看 [决策与路线图](Hyperf_Go_第三轮立项决策与实施路线图.md)。用浏览器直接打开 [离线试算](../../plans/r3/Hyperf_Go_第三轮成本试算.html) 即可调整参数，页面无需联网。查看收益时先选择服务数和对照路线。网页设置不会改写原始文件。

- `references/` 存放评估计划、前两轮报告、组件对照及压测汇总和 Laravel Go 专项报告，保留各自当时的判断。完整决策以本轮为准。前两轮的大型原始验证包没有重复收录。
- [基础参数](../../plans/r3/inputs.csv) 包含工具、内核和使用方的人工与资源假设。人力均按人日，只有产品年现金以万元计。A 优化 PHP，B 采用成熟 Go，原路线 C 拆成 T 独立工具和 K 含工具的轻量内核，D 覆盖主仓 108 个组件的功能或替代方式。
- [组件范围](scope/README.md) 给出 D 的 19 组成本。调整 `scope/assumptions.csv` 中的工作单元或人日，脚本会按组重算。映射核查使用第一轮 `mapdata.json`。其测试列为上游测试文件计数。
- [实施计划](../../plans/r3/roadmap.csv) 和 [试点空表](../../plans/r3/pilot-template.csv) 可直接作为决策复核记录。两项服务对照未启动，空表不代表缺失实测。
- SHA256SUMS 是归档时的校验值。请先验证完整性，再在副本中复跑。Go 验证会写入新的结果文件，耗时字段会变动。

## 成本复算

在解压后的项目根目录运行，Python 3.10 以上，使用标准库，无需网络。

~~~bash
python3 scope/estimate.py --matrix mapdata.json --out checked.csv
cmp checked.csv scope/workpackages.csv
python3 model.py --out recalculated
cmp recalculated/costs.csv output/costs.csv
cmp recalculated/ai.csv output/ai.csv
cmp recalculated/adoption.csv output/adoption.csv
python3 render.py --out trial.html
~~~

更改人月单价、服务数、建设人数和投入比例时可以单独指定。双栈是每个服务额外运行的月数，现金参数为每服务每月万元。下例仅向 `custom` 输出表格，网页中的人数、单价等参数在打开网页后另填。修改基础人日假设后重跑 render.py 才会改变内嵌人日表。

~~~bash
python3 model.py --out custom --rate 4.8 --counts 0,2,8,15 --crew 6 --use 0.8 --dual 3 --cash 0.25
~~~

### 如何读三张表

| 文件 | 行数 | 用途 |
| --- | ---: | --- |
| [成本明细](../../plans/r3/output/costs.csv) | 75 | 5 条路线 × 3 档 × 5 种数量。N=0 只计产品，A、B 为零值占位，N 大于零按迁移存量服务计算 |
| [AI 假设](../../plans/r3/output/ai.csv) | 32 | 中档按只做产品、迁移一个服务分别算四种工时变化。可辅助部分的节省百分比正值代表少用时，负值代表多用时 |
| [存量 Go 接入](../../plans/r3/output/adoption.csv) | 12 | 已有 Go 宿主，只增加 T 相对 B 的工具开发、接入和维护，无迁移和双栈。4 小时为假设值 |

行数均为默认参数下的数据行数。明细表已包括首发行中的各人月，不能再次相加。每个有效人月按 20 日、160 小时计。使用现有办公软件打开带 UTF-8 BOM 的 CSV 即可筛选。

- **首次成本**等于产品、接入、验收、集成、迁移与双栈人月乘单价，再加双栈现金和额外 AI 工具费。默认无新增 AI 折扣和费用。
- **统一运营期**等于首次成本加 3 倍年运营成本。B 和 A 比，T、K、D 和 B 比。纯产品没有每服务回本条件。主表 A 行自比为零。
- **日历口径**按投入人数乘可用比例计算月容量。建设与双栈分别向上取整，双栈期不短于输入的月数。假设集中交付、没有已开始的子项目收益。应用维护全程计入，产品维护从交付后起算。期末尚需一次性成本不含未来维护。
- **立项回本**按立项日起 36 个月的成本差，除以服务数及实验组已上线的完整月数。若缺少可用月份，留空。该门槛未计对照组提前获得的其他收益。人数下界只考虑容量，不含运维团队、等待、角色分工与实际关键路径。
- 工程假设、履约现金与节省工时要分开核实。单价已经按有效人月折算，不能再用投入比例将人力单价放大。没有把框架吞吐换算为业务收入。

## 重跑 Go 验证

建议在 Linux amd64 上用 Go 1.25.5、Python 3.10 以上、Bash、GCC 和可用的 CGO 环境。首次运行需访问 Go 模块源或具备相同的本地缓存，版本由两个子目录的 go.mod 和 go.sum 指定。只在本地生成合成用例和临时 SQLite 库，无需生产数据库、PHP 运行时或外部消息服务。

~~~bash
bash boundary/replay.sh
python3 lint/rerun.py
python3 addon/replay.py
~~~

1. [事务实验](boundary/README.md) 要求复现误传上下文的失败结果，另有一条预期编译失败及一条静态检查会报警的负对照。脚本整体应成功退出。
2. [初始对照](lint/README.md) 在第二轮原文件上定位，再以 16 个可运行变体复测。核对 `lint/comparison.csv`。
3. [扩展对照](addon/README.md) 合并前 16 个和新 4 个变体，用同样的 20 个变体检验两组规则与两种 hfgen 模式。总数是 20。逐例核对 `addon/extended.csv`，运行输出及诊断在 JSON 文件中。定向生成和调参样例不代表真实缺陷率。

如需对比留存结果，运行前在另一目录保留解压副本，比较两张诊断 CSV 的样例、运行时断言和诊断分类，忽略 JSON 与日志中的时间、路径和编译环境差异。
