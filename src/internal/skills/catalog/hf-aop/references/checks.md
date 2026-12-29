# 编译期织入与目标审计的验证

在目标版本运行 `hf help aop gen`，确认切面种类、目标格式与预览开关。

纯 Tag 目标可查询但没有包装。显式 Tag 不得替换含切面的批量注解。跨模块验证请从消费项目和工作区分别运行，改动外部切面后复用构建缓存再测。

用 `hf aop gen --dry-run --kind after --name Observe ./modules/catalog Reader.ReadOne` 预览后置切面。分别验证正常、守卫拒绝、panic 和嵌套退出顺序。用 `BeforePoint` 改参，用 `AfterPoint` 改写多个结果并保留原错误。直接拒绝时 `Returned()` 为真但结果缺失，panic 传播时为假。确认 Go 编译器拒绝用 `BeforePoint` 写结果和用 `AfterPoint` 写参数。

用 `hf test -run '^$' -bench . -benchmem ./modules/catalog` 对照原始业务与织入目标，区分切面、日志和业务分配。

精确绑定 `Save[User]` 时，验证 `User` 及其类型别名命中，底层类型相同的独立定义类型不命中。泛型接收者做相同检查。再改用 `aop.Match("Save")`，确认两个类型均命中。

验证 `aop.Use` 拒绝无约定方法的实例及错误签名。同组先注册 After，Before 拒绝时仍执行 After。Around 重试时同组 Before 和 After 各一次，下游每轮重新进入。核对显式方法与 Use 都只在包初始化时捕获一次接收者。

用不同值验证请求上下文和同类型的业务参数。按首参原名调用 `SetArg`，验证下游接收新值。再验证 `ProceedContext` 单次覆盖后，`Proceed` 仍使用写入的值。无首参上下文的目标上，检查 `p.ProceedContext(child)` 只改变本轮下游切面的上下文，下一次 `p.Proceed()` 恢复原值。

将 usages 输出的泛型实例全名传给 explain、preview 和 gen --dry-run，核对导入别名、实际类型和绑定位置。若不同文件中的同一名称指向不同实例，确认提示冲突且没有生成文件。

对 `aop.Around` 分别验证短路、单次委托和先失败后成功的两次委托。核对外层执行一次、下游分别执行零次、一次和两次。`SetArg` 仅在首次委托前有效。每轮使用入参浅拷贝，指针和切片底层数据仍共享。核对 Point 的结果和错误只来自最近一轮，守卫拒绝时不能读取上一轮的结果。

## 场景一 · 审计覆盖

- 前置 业务包有 Reader.ReadOne、ReadAll 和测试计数，均为普通具体方法。
- 操作 按预览生成 Audit，检查显式绑定。再用匹配规则替换该绑定并排除 ReadAll，运行 `hf go test -count=1 ./modules/catalog`。
- 预期 ReadOne 审计一次，ReadAll 零次，业务结果与错误不变。覆盖清单无独立重复绑定。
- 失败与清理 核对 usages 和内部调用点，恢复测试绑定并按 hf-testing 复测。

## 场景二 · 快照漂移

- 前置 已有两个切面及同步快照，记录非标记区域摘要。
- 操作 改变同一方法两个切面的执行顺序，运行 `hf aop sync --check ./modules/catalog`，再同步和复查。另试对泛型函数和变参方法生成切面。确认变参在切面内为切片，比较省略参数、空切片和已有切片展开。
- 预期 检查发现过期且不改源码，同步后通过。泛型目标用 Match 绑定整个声明，检查两个不同类型实例。around 与 point 模板都用 Point 委托，point 还演示如何读取接收者、参数和结果。
- 失败与清理 只在本次副本用 `hf aop clean ./modules/catalog` 清理标记块，核对非标记内容后恢复。

对第三方绑定，用普通 Go 和 hf 分别运行相同测试，检查真实命中数。模块源码副本验证失败时应回退到临时副本。测分配时将直接传参后写回子切片与展开已有切片分开报告。
