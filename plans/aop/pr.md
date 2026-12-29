# 增强编译期 AOP，支持分阶段切面、串行重试和第三方包织入

在 #5 的编译期织入基础上，应用现在可以把参数校验、重试和结果处理放进同一个 Go 实例，指定它只作用于某个泛型实例，也可以在应用侧为依赖包添加切面。业务调用方继续调用原来的函数或方法。

> [!IMPORTANT]
> **Around 有不兼容变更。** 原来接收 `next` 的切面需迁到 `aop.Point`。第二次串行调用 `Proceed()` 会再次执行下游。请同步升级 hf 和应用使用的 AOP 运行时，尤其要检查写操作是否可能重复执行。原有 `aspect` 包和 `//hyperf:weave` 用法保持不变。

## 主要变化

| 场景 | 修改前 | 本次改动 |
| --- | --- | --- |
| 校验入参、修改返回值 | 支持 Before 和 Around，改结果需要写 Around | 新增 After。Before、Around、After 各有自己的 Point，Go 编译器检查读写权限 |
| 多个切面共用配置 | 以包级函数为主 | 可绑定方法值，也可用 `aop.Use(policy)` 一次绑定实例上的多个阶段 |
| 短路和重试 | 每层最多委托一次 | Around 可跳过、执行一次或串行执行多次。切面自己决定何时重试 |
| 选择织入目标 | 不支持泛型和变参目标 | 支持变参、泛型函数、泛型接收者及泛型切面。可以匹配整个声明，也可只绑定 `Load[int]` |
| 给依赖包加切面 | 目标包可以引用其他包的切面，但绑定仍需写在目标包内 | 消费项目通过 `.hf/aop/<完整导入路径>/bind.go` 选择工作区或第三方包，无需修改依赖源码 |
| 构建和排查 | 已有 `hf go test` 和 `explain`、`usages`、`preview` | 新增 `hf test`，等价于 `hf go test`。查询支持精确实例和外部绑定定位。`gen` 支持 After，Around 模板改用 Point |

## 示例 · 只给 `Load[int]` 增加一次重试

假设 `modules/lookup` 包中的 `Load[T]` 是可安全重复的读操作，返回 `(T, error)`。下面的策略会在请求已取消时提前返回，遇到 `ErrBusy` 时最多再试一次，最后记录一次退出日志。

```go
type readPolicy struct{}

func (readPolicy) Before(ctx context.Context, _ aop.BeforePoint) error {
	return ctx.Err()
}

func (readPolicy) Around(ctx context.Context, p aop.Point) error {
	err := p.Proceed()
	if errors.Is(err, ErrBusy) && ctx.Err() == nil {
		return p.Proceed()
	}
	return err
}

func (readPolicy) After(ctx context.Context, p aop.AfterPoint) {
	slog.InfoContext(ctx, "load finished", "method", p.Meta().Method, "returned", p.Returned())
}

var _ = aop.Require(aop.Bind(Load[int], aop.Use(readPolicy{})))
```

`Load[int]` 首次繁忙、第二次成功时，业务函数执行两次，本组 Before 和 After 各执行一次。调用 `Load[string]` 不会触发这组切面。用 `hf aop explain ./modules/lookup 'Load[int]'` 可以查看绑定顺序和源码位置。

<details>
<summary>三个 Point 的权限、上下文和重试规则</summary>

| 类型 | 能做什么 |
| --- | --- |
| `aop.BeforePoint` | 读取参数、用 `SetArg` 改写入参。目标以 `error` 结尾时，可以返回错误阻止下游执行 |
| `aop.Point` | 读写参数和结果、处理错误、短路，或用 `Proceed` 控制下游调用次数 |
| `aop.AfterPoint` | 读取参数和错误，用 `SetValue` 或 `SetResult` 修改本轮已经产生的业务结果 |

- 三者都能读取目标元信息、接收者和注解。Before、After 也能按业务形参直接绑定。用 `Use` 时，各阶段方法接收 `context.Context` 和对应的 Point，只需实现用到的阶段。
- 目标声明的首参是 `context.Context` 时，Point 切面继承当前层的上下文，否则从 `context.Background()` 开始。首参也按真实名称读写。例如 `SetArg(p, "request", child)` 会改变后续委托的默认值，`ProceedContext(child)` 只覆盖一次。
- `SetArg` 只能在首次委托前调用。每次委托重新进入下游，参数浅拷贝，结果和错误以最近一次为准。指针、切片底层数据和外部副作用不会回滚。Point 只在当前切面内同步使用。
- 已注册的 After 按相反顺序退出。守卫拒绝或 panic 时也可能执行。`Returned()` 表示下游正常返回，业务结果是否存在还要检查 `Result` 的 `ok`。

</details>

## 现有项目如何升级

对于返回 `(string, error)` 的目标，直接透传下游的 Around 可以这样迁移。原来的 `aop.Bind` 或 `//hyperf:aspect` 绑定保持不变。

```diff
-func trace(next func() (string, error)) (string, error) {
-    return next()
+func trace(p aop.Point) error {
+    return p.Proceed()
 }
```

- `Proceed()` 返回下游错误。业务结果通过 `aop.Result[T](p, i)` 读取、`aop.SetResult(p, i, value)` 写回。下标从 0 开始，末尾的 `error` 单独处理。目标没有末尾 `error` 时，切面也不能返回错误。
- 移除 `aop.Next`、`aop.Gate`、`aop.ErrNextCalled`。前一次委托尚未结束时重入返回 `aop.ErrProceedInProgress`。直接调用泛型访问器的写法不变，单独保存函数值时可能要补齐类型参数，如 `aop.Arg[string, aop.Point]`。
- 强类型 Before、After 的 `context.Context` 优先匹配同名业务参数，再尝试绑定首参上下文。升级时请检查同类型的多个入参。显式 Tag 覆盖带切面的批量注解会报错，替换配置请用同一注解规格的 `With`。

## 构建可靠性和性能

沿用 Go 的 `-toolexec`。编译器使用 `golang.org/x/tools/go/ast/astutil` 重写语法树和管理导入。修复工作区成员变更后漏织入、跨包切面只改函数体时复用过期缓存、纯 Tag 目标预览异常，以及生成模板丢失构建条件等问题。检查与编译复用同一组外部绑定输入。第三方模块副本经过校验后可跨构建复用，原模块缓存保持只读。链式 `WithFunc` 和 `WithMetaFunc` 按绑定书写顺序初始化提供函数。

生成器按切面实际访问的参数和结果生成代码，直接调用切面。静态注解在包初始化时创建并复用。下面用**相同的 Reader 业务代码**对比两版编译期 AOP，一次操作经过两层审计和一次守卫判断。

| Reader 路径 | 分配字节 B/op | 分配次数 allocs/op | 耗时中位数 ns/op |
| --- | ---: | ---: | ---: |
| 正常读取 `42` | 520 → 72 | 9 → 5 | 209.3 → 108.0 |
| 拒绝读取 `private` | 528 → 80 | 9 → 5 | 193.8 → 99.85 |

本地基线 `7357e90` → 当前工作树。Go 1.27.0，darwin/arm64，`GOMAXPROCS=1`，每项 500 ms，两版交替运行三轮。耗时仅供本机对照。Reader 包含日志、字符串拼接和错误构造，和下列固定基准分开统计。

## 验证范围

- Go 1.26.12 和 1.27.0 各 35 项固定基准均为 **0 B/op、0 allocs/op**。变参字面量读取后写回子切片的 `ResliceLiteral` 单列为 16 B/op、1 alloc/op。
- Go 1.27.0 的运行时、织入器及相关 CLI 专项竞态测试通过。独立应用验证了上例的重试成功、次数上限、提前取消以及其他泛型实例不命中。
- 真实客户端分别在原生 Go 和 HF 织入模式下通过对照测试。go-redis 使用 miniredis，GORM 使用内存 SQLite，gRPC 使用 bufconn。未连接生产服务。

## 已知限制

- 原生 `go build` 不会启用织入。普通源码中的 `aop.Require` 在包初始化时检测漏织入。仅在隐藏目录 `.hf/aop` 中声明的 Require 会随文件一起被原生 Go 忽略。关键策略应使用 HF 构建并验证最终产物的行为。
- 外部绑定目前应使用真实目录。已复现 `.hf/aop` 指向目录链接时，`hf check` 通过但切面未执行。标准库、Go 工具链源码及 AOP 运行时不在支持范围内。
- 动态注解同时通过形参和 Point 读取时，提供者可能执行两次。依赖同一份值的切面应只选一种读取方式。

---

## 提交 PR 前核对（以下内容留在仓库）

首行用作 PR 标题，正文复制到上方分隔线为止。以上数据来自 2026-12-29 的本地分支 `feat/aop-reliability`，基线为 `7357e902725c60623302f331572db853fcec63f7`，已包含 #5。

- [ ] 对齐上游目录。核对时官方 `main` 为 `7356412d1e0f8b57c388ce6e05405908672436ba`。上游 #66 已将 Go 包移至模块根目录。本分支仍使用 `github.com/hyperf/hf/src/aop` 和 `./src/cmd/hf`，需与上游的 `github.com/hyperf/hf/aop` 和 `./cmd/hf` 对齐。同步核对手册、测试夹具和 Skills 的新位置。
- [ ] 先处理[待办中的防漏问题](todo.md)，复核动态注解求值与首参同名冲突。按实际修复情况更新正文中的限制。本文没有将 `hf aop list` 等计划项算作交付。
- [ ] 在合并后的代码上复跑专项测试、分配基准和第三方对照。上表使用相同的 Reader 源码、测试及 [BenchmarkRead](../../scripts/bench-aop.py)，分别用本地基线和工作树的 hf 编译。它与[早期开发阶段的测量](benchmark.md)基线不同。当前记录不涵盖上游最新布局、Go 1.28 RC 或完整 CI。

**审阅入口**　[使用手册](../../docs/core/aop.md) · [Around 迁移](../../docs/core/aop-migration.md) · [泛型与重试](instances.md) · [外部绑定集成测试](../../src/cmd/hf/aop_overlay_test.go) · [第三方客户端对照](../../scripts/check-aop-clients.sh) · [API 快照](../api.txt)
