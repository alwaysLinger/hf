# hfgen · 同包构造函数与方法拦截原型

从模块根目录运行，使用 Go 1.25 工具链。生成器只依赖标准库。完整业务测试另需模块依赖与 SQLite 构建环境。若工作目录没有可用 Git 信息，可为命令加 `-buildvcs=false`。

~~~bash
go run ./cmd/hfgen -dir ./lead -exclude manual.go
go run ./cmd/hfgen -dir ./lead -exclude manual.go -check
go test -count=1 -cover -v ./cmd/hfgen
go test -count=1 ./lead
~~~

第一条命令写入 [lead/zz_generated.go](../../../../src/archive/assessment/R2/lead/zz_generated.go)。第二条重新生成并按字节比对，不写文件。输出缺失、过期或图不合法时以非零状态退出。`manual.go` 是手写对照组，刻意直接使用原始构造函数，因此在实验中显式排除。去掉该参数可观察拦截绕过诊断。

## 生成规则

- 入口默认是 `Generated(st *Store) Service`，可用 `-factory`、`-input`、`-target` 改名。生成器不负责资源初始化与关闭。
- 在包级构造函数前紧贴一行 `//hf:provider`。依赖从参数类型获取，构造函数只返回一个本地类型或一级指针。根接口按方法集选择实现，其他接口用 `//hf:provider as=Repo priority=10` 明确绑定。默认优先级为 0，最高优先级相同即拒绝。输出列出命中的覆盖关系。
- 只有目标可以到达的依赖才参与求解。检测缺失、同优先级冲突和循环时输出路径。单次工厂调用中按键复用依赖，不跨调用共享。
- 在具体方法前紧贴 `//hf:around Intercept`。钩子接收原参数和一个同签名的 `next`，返回值与原方法一致。多条注释可分别指定 `priority=整数`，按数值从高到低进入，相同优先级按书写顺序。重复钩子、未知钩子、未匹配的方法注释会报错。根实现至少需一个受保护方法。其余无标记的方法直接转发。
- 输出普通 Go 源码，保留静态类型和接口断言。每个被包装方法都会列出执行顺序。应同时运行生成校验和编译测试，任一失败都阻止发布。

## 重现漏拦截

~~~bash
go test -count=2 -v -run '^TestKnownBoundary$' ./cmd/hfgen
~~~

测试将 [最小输入](../../../../src/archive/assessment/R2/cmd/hfgen/testdata/indirect/dispatch.go) 和 [运行时断言](../../../../src/archive/assessment/R2/cmd/hfgen/testdata/indirect/dispatch_test.go) 复制到独立临时模块，执行生成、只读校验、编译与调用。三条路径均返回 7，业务方法各执行一次。

| 调用路径 | 审计次数 | 原因 |
| --- | ---: | --- |
| `wrapped.Submit` | 1 | 进入包装器 |
| `dispatch(wrapped)` | 1 | 接口持有包装器 |
| `wrapped.Retry → dispatch(raw)` | 0 | 未标记的 Retry 传入原始接收者，接口持有的动态值绕过包装器 |

此用例通过表示成功重现漏检，不能据此声称覆盖所有调用。迁移时应让外层调用包装好的接口，或把需要统一保护的操作拆成显式依赖。事务等必须生效的业务约束应在业务实现内保证。

下面各条命令预期返回非零状态，可分别观察直接自调用、构造函数引用和原类型字面量的错误位置。

~~~bash
go run ./cmd/hfgen -dir ./cmd/hfgen/testdata/selfcall -check
go run ./cmd/hfgen -dir ./cmd/hfgen/testdata/rawconstructor -check
go run ./cmd/hfgen -dir ./cmd/hfgen/testdata/rawliteral -check
~~~

## 可选严格检查

`-strict` 只增加本包静态检查，不改变默认行为、生成代码和运行时调用。第一条命令在真实 lead 包通过，第二条命令预期被拒绝。

~~~bash
go run ./cmd/hfgen -dir ./lead -exclude manual.go -strict -check
go run ./cmd/hfgen -dir ./cmd/hfgen/testdata/indirect -strict -check
go test -count=1 -v -run '^TestStrict' ./cmd/hfgen
~~~

严格模式检查受保护实现上的全部方法，包括未标记的 Retry。根据变量身份定位接收者，只允许它直接作为字段或方法选择器左侧的表达式。默认检查仍会拒绝直接调用受保护方法。上述漏拦截样例在 `dispatch.go:27:56` 被严格模式定位到 `dispatch(c, r)` 的 c。返回接收者、传给函数、闭包中返回接收者及赋值给局部别名均被拒绝，局部同名变量可以通过。

- 误报范围包括仅作只读用途的局部别名、与 nil 比较等非选择器用法。测试已验证本地别名的保守拒绝。
- 漏报仍然存在。[严格模式测试](../../../../src/archive/assessment/R2/cmd/hfgen/strict_test.go)中，受信任的构造函数令 `v.self = v`，把原对象预先存入接口字段。方法中通过 `c.self.Submit(n)` 选择该接口时仍能通过。该测试只检查静态放行。另一个独立脚本 [strict.py](../../../../src/archive/assessment/R2/tools/strict.py) 实际重现审计为 0，拆分入口后变为 1，见 [运行日志](../../../../plans/r2/results/strict-runtime.log)。该规则没有跨函数追踪对象流动。

## 实测与适用边界

[测试日志](../../../../plans/r2/results/hfgen.log) 记录了 Go 1.25.5 下的 13 个顶层测试、26 个子测试及独立编译验证。生成器语句覆盖率为 88.1%，该数值不能代表 Hyperf 行为覆盖率。优先级测试还实际执行了多层切面、相同优先级排序、短路、图内共享与图间隔离。

1. `go/build` 按本机默认构建条件筛选单个目录，跳过测试、指定排除文件与本工具输出。未复现多包加载、外部自定义构建标签、泛型、嵌入接口、别名和任意复杂签名。方法类型仅支持具名类型、一级指针及默认包名的 `context.Context`。
2. `go/types` 仅检查本包能解析的符号，不加载外部依赖，不把无关的类型错误当成扫描失败。原构造函数引用、直接使用具体类型和受保护方法的具体接收者选择可被拦住。原类型引用检查偏保守，可能拒绝无害声明。接口值跨函数流动、反射、第三方包及其他未扫描文件仍需运行时验证。
3. `-check` 比对生成物，不是源文件哈希。方法体改动未改变装配或拦截结构时，输出允许保持不变。它不能替代编译及业务回归。
