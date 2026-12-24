# Go 原始接收者绕过审计的静态检查对照

Go 1.25.5，Linux amd64。使用 go-ruleguard v0.4.5 与 DSL v0.3.22，以及第二轮 hfgen 的六个原始非测试源文件。样本仅用于检验原始接收者调用，不评价 DI、代码生成便利性或生产缺陷率。

## 复测

将 Go 1.25.5 与 Python 3 加入 PATH，在本目录执行 `python3 rerun.py`。首次运行需要从 Go 模块源下载依赖。脚本按 go.mod 与 go.sum 编译两种工具，临时目录结束后自动删除，只保留 [comparison.csv](../../../plans/r3/lint/comparison.csv) 和 [evidence.json](../../../src/archive/assessment/R3/lint/evidence.json)。后者包含工具版本、源文件摘要、第二轮原样例的诊断、逐例 Go 源码、退出码与运行断言。

先对 [第二轮原文件](../../../src/archive/assessment/R3/lint/testdata/indirect/dispatch.go) 作独立静态检查。Ruleguard 两套规则都报出 dispatch.go 第 27 行第 47 列，hfgen 默认通过，严格模式定位同一行第 56 列的接收者。此探针不计入下表。

## 16 个可执行变体

[样本表](../../../src/archive/assessment/R3/lint/cases.json) 仅替换 [服务代码](../../../src/archive/assessment/R3/lint/core.go.in) 的 Retry 方法体。每次先运行 [Go 测试](../../../src/archive/assessment/R3/lint/oracle_test.go.in)，再把同一源文件交给四项检查，不分析测试代码或生成物。所有样本均返回 7 且业务恰执行一次。9 个样本的审计次数为 0，7 个为 1，分别作为缺陷与正常标记。统计按样本计，单个样本有警告即算工具报出。

| 检查方式 | 检出 | 漏检 | 误报 | 正常通过 |
| --- | ---: | ---: | ---: | ---: |
| [Ruleguard 定向规则](../../../src/archive/assessment/R3/lint/rules.go) | 4 | 5 | 0 | 7 |
| [Ruleguard 扩大匹配](../../../src/archive/assessment/R3/lint/wider.go) | 6 | 3 | 1 | 6 |
| hfgen 默认 | 4 | 5 | 0 | 7 |
| hfgen 严格 | 7 | 2 | 4 | 3 |

两个 Ruleguard 方案均为本实验手写的规则，使用 [类型匹配 DSL](https://github.com/quasilyte/go-ruleguard/blob/v0.4.5/_docs/dsl.md#L184-L205)。第一组匹配指定 dispatch 的首个参数和直接 Submit 调用，均限制为具体类型 `*Core`。第二组将检查扩大到任意调用的首个参数及 Submit 方法选择器，覆盖了改名后的 relay 和方法值。宽规则是在看到首批 15 个样本后添加的，第 16 个样本随后加入，用一次安全的 trace(c) 暴露宽规则误报。原始 15 项汇总另见 evidence.json 的 summary_initial_15。本实验含定向调参，不是独立盲测。

- 两套 Ruleguard 规则均能区分 dispatch(c, r) 与 dispatch(wrapped, r)。默认 hfgen 还识别了方法值，但漏掉 dispatch(c, r)，与定向规则的总数相同、命中集合不同。
- 相比宽规则，严格检查多检出一例将 c 赋给 Service 接口变量后转发的漏审计，同时额外误报只读别名、nil 检查、显式包装三个正常样本。安全 trace(c) 两者都误报。
- c.self.Submit(r) 与 dispatch(c.self, r) 均漏检。受信构造函数已将原始对象保存在接口字段中，当前规则没有还原这个动态对象。调整规则、使用不同构造约束或增加数据流分析可能改变结果。
- 现有工具加少量有针对性的规则已能复现第二轮的关键诊断。建议在真实服务上复核新增检出和误报成本，保留运行时契约测试。单凭这组样本不足以证明应维护新生成器。
