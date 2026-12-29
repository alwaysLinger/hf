# 编译期 AOP 可靠性与扩展计划

基线为 hyperf/hf main 的 `7357e902725c60623302f331572db853fcec63f7`。对应 [PR #5 评审](https://github.com/hyperf/hf/pull/5#issuecomment-8166943372)。评审针对较早代码，合并后复现的问题按下面的行为验收。仅修改编译期 AOP，保持既有 `//hyperf:weave`、DI 和默认 Go 工作流兼容。不增加运行时注册中心、反射分派或业务专用切面。

后续的变参、泛型、真实客户端和模块缓存验收见[扩展计划](targets.md)。下文保留原验证环境和当时的临时副本策略。

## P0 正确性

- [x] 工作区按 Go 选中的主模块集合识别归属。应用调用兄弟模块与在工作区根执行库测试应命中同一切面。查询指定库包的导入路径，应用检查和构建沿用同一依赖图。排除未加入的嵌套模块、仅路径前缀相同的外部依赖，测试包变体也应遵守边界。
- [x] 工作区成员变化时，复用同一 GOCACHE 也应重新判定归属。Point 经转发包多层别名传递时，仅改切面函数体、保持导出签名不变，也必须重新进行静态校验。热构建不能接受查询已拒绝的调用。
- [x] 纯 Tag 元数据可查询、可构建，目标函数原样执行。没有可织入的钩子时 preview 给出可理解的诊断，不能生成空包装或 panic。
- [x] 复现用例先在旧版本确认，再纳入自动回归。覆盖 `explain`、`usages`、`preview`、`check` 和真实编译，核对业务返回值。

## P1 合约与增强

- [x] 显式注解覆盖批量默认值不能取消 BindWithContext。定义同类型 Tag、AnnotationSpec、Require 的优先级和冲突处理。错误指出源位置。
- [x] gen 复制源码生效条件，覆盖自定义标签、平台文件名和组合条件。不确定适用范围时拒绝写入。
- [x] 统一通过 Point 同步串行委托，明确重入、过期和结果缺失时的行为。核对守卫拒绝与真实零值返回时清除错误的差异。
- [x] 让消费项目能为其他包指定绑定。按完整导入路径选择，显式启用，复用现有 Bind、Match、Before 和 Around。支持工作区和第三方依赖，禁止修改依赖源文件和模块缓存。包名、签名、匹配和导入环错误必须可诊断。
- [x] 优先复用 hf build 和 hf run。测试入口保留 Go 参数透传。既有应用的帮助、检查、打包和退出码要保持一致。为外部绑定说明原生 go build 的实际行为。

## P2 性能与防漏

- [x] 同业务对比生成式 weave 与编译期 AOP，分别记录通过和拒绝的 ns/op、B/op、allocs/op。区分冷、热和改动单个文件的构建。记录环境、次数和限制。
- [x] 减少 Point 逃逸分配。验证嵌套调用、短路、异常与过期句柄，不回收仍可能被引用的帧。
- [x] 评估更强防漏与持久化源码导出。普通 Bind 在原生 go build 中没有效果。Require 在包初始化时失败，不能把它当编译错误。持久化包装必须解决原方法重名、源码同步、测试变体和回滚，暂保留生成式 weave 给必须直接 go build 的项目。
- [x] 两位独立 Go 审核者分别核对构建正确性、运行时语义和性能。补反例并复测。

## Point 分配优化验收

- [x] P0 使用 Go 的逃逸分析。生成代码直接调用切面，复用静态注解槽，按需生成可替换上下文的委托。保留原有 Invoke 桥接给固定在旧运行时的应用。
- [x] P0 Before 与 After 直接调用。After 按退出时的参数值执行，验证优先级、逆序、错误、守卫和 panic。直接调用 recover 的后置函数无法截获下游 panic。
- [x] P1 仅在需要接收者、上下文替换、错误控制或无返回值透传时生成完整状态。两位独立审核者复查静态初始化、跨包私有切面、失效句柄和旧运行时。补充旧语言版本模块的泛型函数桥回归。
- [x] 分配预算与结果见[独立消费项目基准](benchmark.md)。简单 Around 原目标每层至多一次，完整 Point 至多两次。将已验证的整数用例收紧为零分配，实测边界单列。

## 设计依据

[LoongSuite 入口](https://github.com/alibaba/loongsuite-go/blob/9576e3840ff9cbf58f593fef8dd01a3439d61cc8/tool/otel/main.go#L123-L135) 实际使用 `otel go build`。[预处理](https://github.com/alibaba/loongsuite-go/blob/9576e3840ff9cbf58f593fef8dd01a3439d61cc8/tool/preprocess/preprocess.go#L158-L204) 为底层 Go 构建注入工具代理。其 [第三方示例](https://github.com/alibaba/loongsuite-go/blob/9576e3840ff9cbf58f593fef8dd01a3439d61cc8/pkg/rules/mux/mux_server_setup.go#L17-L40) 使用 linkname。HF 让 Go 在编译前看到真实导入边，保留类型和循环依赖检查，避免默认全量重编译。命令封装只对经过该入口的构建生效。

[Orchestrion 的设计](https://datadoghq.dev/orchestrion/docs/)也通过 `-toolexec` 处理编译单元，可为依赖插桩。HF 保留显式的 Go 函数和导入路径，不引入第二种规则文件格式。两项调研为文档与源码审阅，未运行两个工具。

## 注解是否符合 Go 的习惯

建议保留当前类型注解，继续让简单场景使用已有的指令。两者共用绑定校验和包装生成。给具体业务起一个简写有可行性，本轮不添加注解注册机制。

### 现有实现

1. [公开声明](../../src/aop/annotation.go)用 `AnnotationSpec[A]` 表示命名的非接口类型 A。使用包级 `var policy = aop.Annotate[Audit](...)` 关联切面。With 接受具体值，WithFunc 和 WithMetaFunc 接受类型明确的提供者。Tag 只附加元数据。普通 Go 编译器会检查类型、可见性和导入关系。
2. [标记识别](../../src/internal/aop/declaration.go)使用 go/types 的包路径和符号身份，避免把用户的同名函数当成框架调用。[注解展开](../../src/internal/aop/annotation.go)按类型身份合并，再把切面加入现有调用链。声明位置、常量参数名、匹配范围、目标与切面形参是否兼容等限制由 HF 在织入前检查，单独执行 go build 无法验证全部规则。
3. [生成器](../../src/internal/aop/emit.go)生成直接调用。普通 With 的值在包初始化阶段求值一次，生成时必须保留原表达式的类型上下文。按需调用的提供者可能多次执行。Point 只携带本层实际读取的槽，`aop.Annotation[Audit](p)` 扫描这些槽并做泛型类型断言。没有反射调用或全局动态注册表。参数槽、闭包和结果帧仍有分配成本。

### 指令边界

已有的 `//hyperf:before Normalize` 与 `//hyperf:aspect Audit priority=20` 是 [HF 解析的 Go 注释](../../src/internal/aop/scan.go)。[参数解析](../../src/internal/aop/options.go)支持简单字面量。自定义 `//hf:trace` 可以作为同类简写，但需要约定它对应的 Go 符号、作用域、冲突和未解析时的处理，不能假定 Go 编译器认识这个名字。不要扩展 `//go:` 命名空间，也不要在注释里再实现一门描述结构体和函数的语言。

| 用途 | 建议 |
| --- | --- |
| 一个本地函数加简单前置处理 | 用现有 `//hyperf:before Normalize`，不需要额外标记对象 |
| 指定具体策略、结构体配置、批量选择和排除 | 在 Go 文件中使用 Bind、Match、Annotate，保留 IDE 跳转与重命名能力 |
| 引用第三方目标或私有方法 | [由应用提供绑定](../../docs/core/aop.md#在应用中为其他包添加切面)，在目标包上下文静态编译，避免让依赖反向导入应用入口 |
| 未来业务别名 | 优先评估同包、唯一可解析的包级规格。先支持无参简写，歧义或缺失时报出文件和行号，保留显式 Bind 作为完整表达形式 |

## 实施与验收

- [工作区与缓存回归](../../src/cmd/hf/aop_scope_test.go)覆盖同一工作区从不同位置启动、嵌套模块、同名模块换目录、显式文件和 `-trimpath`。外部 Point 切面只改不可达代码时必须重新检查。外部 AnnotationSpec 只变优先级时，调用顺序从 12r 变为 21r。私有切面保持可用。
- [消费项目回归](../../src/cmd/hf/aop_overlay_test.go)使用本地文件代理提供隔离的版本依赖，验证 Check、Explain、构建产物、测试、覆盖率、标签、私有函数、清理以及原生 go run 的基线。当时另测已移除的强类型环绕委托、守卫结果、具名字符串类型的 With 和 Tag。没有进行远程发布。
- [注解与构建约束](../../src/internal/aop/binding_regression_test.go)及[旧式标签](../../src/internal/aop/generate_constraints_test.go)与 go/build 选文件结果对照，包括文件名、现代标签、旧式块注释与 BOM。异平台仅验证约束选择。
- [性能和复测方法](benchmark.md)区分同业务对照和实现前后对照。不要用短时样本推导线上吞吐。
- 两位未参加实现的 Go 审核者分别核查编译代理与运行时。针对发现的问题增加测试，包含被排除的绑定意外启用、外部规格的私有桥接和缓存、类型上下文丢失、声明顺序和旧式标签误判。这里只记录审核覆盖范围，不表示没有其他缺陷。

## 风险、回退和后续工作

- 绑定文件只对当前构建图生效。Go 禁止在模块缓存内做 overlay，版本依赖使用临时副本和仅在构建中可见的模块替换。应用校验和构建共用一份副本。暂不保证二进制可复现，工具读取 build info 时可以看到临时路径。大模块、cgo 和复杂嵌入资源应单独做构建评估。无此需求的项目没有新增配置。
- inspect 使用 Go 当前的包选择，写入类命令仅面向主模块。hf run 和 hf dev 保留默认工作区隔离，需要 go.work 时显式设置 GOWORK。开发服务监听应用根目录的绑定。应用外部文件变化仍需手工重启。
- 新版本会拒绝原本静默丢失切面的 Tag 覆盖。改成同一规格 With 或把 Tag 换成独立的元数据类型。解除额外增强只需移除消费侧的 bind.go 并重新构建。回退前清理可选快照，不需要还原依赖模块。
- 后续优先评估构建信息稳定性、给只使用外部绑定的项目增加可独立校验的构建凭证，以及按真实应用热点继续减小调用帧。持久化导出要先证明重名、导入、标签和源码清理可逆，本轮不引入。

## 本地复测入口

以下命令以仓库根目录为工作目录。CLI 集成用例需要能在临时目录运行生成的程序。测试中使用的文件代理与回环监听均在本机。

~~~sh
export GOWORK=off GOTOOLCHAIN=local
make generate
go run ./src/cmd/hf check .
go test -race -count=1 ./src/aop ./src/internal/aop ./src/aspect ./src/weaving ./src/internal/skills
go test -race -count=1 -timeout=12m -run 'Test(AOP|ParseAOP|ToolHelp|ListToolCommands)' ./src/cmd/hf
go test -race -count=1 -timeout=15m -skip 'Test(AOP|ParseAOP|ToolHelp|ListToolCommands)' ./src/cmd/hf
go vet ./src/aop ./src/internal/aop ./src/cmd/hf
go run ./src/internal/apicheck -check plans/api.txt
python3 scripts/check-layout.py
python3 scripts/m52-check.py
python3 scripts/bench-aop.py
~~~

单独验证真实依赖时，使用 [xxhash v2.3.0 示例](../../docs/core/aop.md#在应用中为其他包添加切面)。核对 explain 中的缓存源文件与消费侧 bind.go，比较两种构建的返回值并运行 `go mod verify`。本机已验证该版本的 Sum64String，原生调用保持原值，织入后输入 "1" 和 "2" 结果相同。又在这个声明 Go 1.11 的依赖上验证了使用具名字符串类型的注解，生成文件使用自己的语言版本，不改变依赖中其他文件的解释方式。

### 2026-12-29 调用帧优化复测

- Go 1.27.0 在独立应用中运行完整基准。Go 1.26.2、1.27.0 分别运行 `python3 scripts/bench-aop.py --check-allocs`，原生对照及 11 个织入用例都通过。大值接收者的独立测试另见[基准说明](benchmark.md)。
- 两版工具链的 aop 运行时和内部生成器通过竞态测试。Go 1.27.0 额外验证旧切面、织入器、内置指南及 CLI 的 AOP、帮助和应用发现专项。CLI 命令 `go test -race -count=1 -timeout=20m -v ./src/cmd/hf -run 'Test(AOP|ParseAOP|.*Discovery|.*List.*|.*Help.*)'` 有 17 个顶层用例通过，无跳过。内置指南测试需要本地回环端口，允许监听后复测通过。
- 验证 3 份 Point 预览代码对应的源示例编译。用独立的 minimal 应用运行 After 示例，优先级 70 时正常和拒绝均执行，改为 50 时拒绝不执行。另用未升级的运行时验证原有调用链和上下文替换。外部 go 1.17 模块中使用带 Go 1.26 构建标签的注解文件，私有切面带泛型参数时能正常编译、执行。
- 执行 make generate、主应用检查、go vet、布局与内置指南目录检查。公开 API 保留原有 1,493 项，新增 7 项含 After 及生成代码调用接口，286 项既有契约兼容。未跑整仓 CI 或完整工具链矩阵。

### 2026-12-29 调用帧优化前的本地结果

- darwin/arm64、Go 1.27.0。运行生成与检查，主应用报告 43 个声明、10 个构造函数。运行时、内部编译器、旧切面、织入器和内置使用指南的包级竞态测试通过。go vet、布局和内置指南清单通过，公开 API 快照匹配 1,493 项。没有新模块依赖。
- CLI 早期整包回归发现命令清单仍期待 52 项。更新至 53 项，并增加 `hf help test` 行为断言。修复后按上述互补的两组命令在相同本地代码上复测，核对 90 个顶层测试名无重叠、无遗漏。AOP 和帮助相关 12 项通过，其他 77 项通过，TestLiveReverseMigration 需要专用 MySQL 实例，跳过 1 项。未用早期超时运行计算结果。
- Go 1.26.2 额外执行工作区、外部绑定、调用合约、类型注解与构建约束等专项。复审补充了 `-trimpath --` 同名文件和旧语言版本依赖的注解用例，验证了附加绑定受构建标签控制、依赖自身原有指令不会被顺带激活。Go 1.27.0 完整覆盖了新增反例。
- 没有运行整仓工作流、Go 1.26.12 或 Go 1.28 RC 工具链矩阵。以上是本地改动验证，不表示远端 CI 或发行验收。
