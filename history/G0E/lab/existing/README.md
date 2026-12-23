# G0-E 既有 DI 工具独立对照

**结论**　这个小图里的五类结构错误，Google Wire 可以在生成时拒绝，Uber Fx 可以在测试中调用 `fx.ValidateApp` 查出。两者都能在第三个资源启动失败时先释放写端，再释放读端。对已有 Go 服务，值得先尝试把角色类型、行为断言和生命周期约定加入现有的项目模板。仅凭这些能力，尚无证据支持另写一套 DI 引擎。

## 范围

- 使用真实 [Wire v0.7.0](https://github.com/google/wire/tree/v0.7.0) CLI 与 [Fx v1.24.0](https://github.com/uber-go/fx/tree/v1.24.0)，共用 `Config`、`Service`、事件记录器、业务断言。运行环境为 Linux/amd64，模块声明 Go 1.26.0。Go 1.27.0 为主测，Go 1.26.12 为复验。均使用上游原版 Wire 及其依赖 `x/tools v0.24.1`。二进制构建信息见各版本日志首段。两版阶段与事件一致，正常注入器逐字节相同。Wire 别名冲突的诊断文字略有差异，Go 1.26.12 显示 Endpoint，Go 1.27.0 显示 Read。
- 图中配置提供读端、写端与观察者，三者注入服务。以同构的 `Read` 和 `Write` 两个具名类型表达角色，另测退化到同一 `Endpoint` 别名的情况。验收要求读端为 replica、写端为 primary，观察者开启。资源访问用可注入故障的同步函数模拟，没有连接数据库。
- Wire 调用实际生成的注入器，资源在构造时启动。Fx 在构造时注册生命周期钩子，`fx.Invoke` 请求服务，`App.Start` 执行启动。`fx.ValidateApp` 在另一个进程中单独执行。两种方式的启动位置不同，比较的是可观测效果。
- 每个工具有九个共用变体，Fx 另测两组命名注入。正常变体还执行三次失败注入和一次二次关闭。Wire 额外验证旧产物。五类结构错误只计一次，不以 Go 版本数、验证方式或执行次数扩充样本。本组独立于主线服务统计，未计时，也未测人工投入。

## 逐项结果

| 输入或操作 | Wire v0.7.0 | Fx v1.24.0 |
|---|---|---|
| 正常图 | 生成两次字节一致，构建、业务和回收通过 | ValidateApp、New、Start、业务和 Stop 通过 |
| 缺失观察者 | 生成拒绝，缺 Observer | ValidateApp 与 New 均拒绝 |
| 两个观察者 provider | 生成拒绝，列出两个位置 | ValidateApp 与 New 均拒绝 |
| 读写依赖成环 | 生成拒绝，列出环 | ValidateApp 与 New 均拒绝 |
| 观察者产出其他具名类型 | 生成拒绝，目标 Observer 无供应者 | ValidateApp 与 New 均拒绝 |
| 读写都退化为 Endpoint，无标签 | 生成拒绝，服务参数重复 | ValidateApp 与 New 均拒绝，Endpoint 重复 |
| 两个合法角色读错对方的 DSN | 生成和构建通过，行为断言失败 | ValidateApp、New、Start 通过，行为断言失败 |
| 注册额外且无人使用的 int | 生成拒绝，指出 unused provider | 通过，额外构造器未运行 |
| 连调两次关闭，外加 sync.OnceFunc | 仅执行一轮回收 | 仅执行一轮回收 |

Fx 的五个结构错误变体都能通过 `go build`，随后运行验证函数或构建应用才能发现。日志中测试程序以 JSON 报告阶段和错误，退出码 0 表示报告成功输出。脚本逐项核对返回阶段、事件和预期错误，断言失败才终止。Wire 负例要求生成命令失败且未留下生成文件。读写别名冲突仅涉及无名称、无标签的直接注册，另在两个版本上用 Fx 的 ResultTags 区分同一类型的读写端，正确声明 ParamTags 时业务通过。只将服务参数的两个合法名称互换后，ValidateApp、New 和 Start 仍然通过，业务断言读到 primary、replica 而拒绝。详见各版本 roles.log 及 [Fx API](https://pkg.go.dev/go.uber.org/fx@v1.24.0#ResultTags)。

## 生命周期与生成物

`+` 表示启动成功，`!` 表示启动失败，`-` 表示释放。正常路径均为 `+read +write +observer -observer -write -read`。

| 故障点 | 两个工具的事件顺序 |
|---|---|
| 第一个资源 | `!read` |
| 第二个资源 | `+read !write -read` |
| 第三个资源 | `+read +write !observer -write -read` |

这只覆盖已成功启动资源的释放。构造器或 OnStart 在返回错误前已局部申请资源时，需要自身处理。Wire 原始 cleanup 连调两次共记录六次释放，Fx 本例两次调用 Stop 共记录三次。若产品承诺可以反复关闭，Wire 调用侧应验证幂等性。本轮未测并发关闭、超时、释放报错或重启。

生成物漂移实验只修改 Wire 的 provider 选择，换成会禁用观察者的构造器，保留原构造器。使用旧生成物时构建与原业务测试仍通过，`wire check` 也通过。`wire diff` 返回 1 并指出新函数。重新生成后差异消失，程序仍能编译，业务断言发现观察者被关闭。因此 CI 需要分别检查生成物同步和行为正确性。

## 复验入口

进入本目录，在 Linux/amd64 使用 Bash、Python 3 及目标版本 Go 的 go 和 gofmt，执行 `bash run.sh`。脚本用临时目录安装指定版本的生成器并预取模块，首次安装需访问 Go 模块代理。之后关闭模块代理，在隔离目录按变体生成源码、测试并清理。不要用 Python 的 -O 模式。切换 Go 版本时将对应工具链 bin 置于 PATH 首位。

- `fixtures/*.go.in` 是正常源码，`run.py` 的 variant 和 stale 函数包含共用变体及生成物实验，另有 roles.py 运行真实 Fx 命名注入对照。
- `raw/go1.27.0/` 和 `raw/go1.26.12/` 分别保存命令、退出码与合并输出 `trace.log` 与 `roles.log`、正常注入器 `wire_gen.go.txt` 及 `summary.json`。记录已规范化临时路径、Go 工具链根目录与内存地址。根目录摘要对应 Go 1.27.0。重新执行会改写相应版本记录。
- 参阅 [Wire 指南](https://github.com/google/wire/blob/v0.7.0/docs/guide.md)、[Fx 生命周期](https://uber-go.github.io/fx/lifecycle.html) 与 [ValidateApp](https://pkg.go.dev/go.uber.org/fx@v1.24.0#ValidateApp)。[Wire 仓库](https://github.com/google/wire) 已于 2025-08-25 归档。两个版本在此图上可运行，无法据此保证后续 Go 版本或任意项目兼容。
