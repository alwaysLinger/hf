# 面向切面编程

[开发手册](../README.md) · [依赖注入](di.md) · [调用上下文](context.md)

切面把审计、参数规范化等横跨多个方法的逻辑放到业务方法外层。HF 提供两种织入方式，可以按目标逐步采用。

| 需求 | 声明与构建方式 |
| --- | --- |
| 保留原生 Go 测试和构建流程，或需要多次调用下游 | 使用 `src/aspect` 和 `//hyperf:weave`。运行 `hf generate .` 生成公开方法，提交对应包装文件 |
| 直接增强已有函数或方法，按签名改参、读取注解或修改结果 | 使用 `src/aop`。通过 `hf go test`、`hf go run` 和 `hf build` 织入，每层最多委托一次 |

下文以第一种方式实现审计。已有项目可按[迁移指南](aop-migration.md)保留公开接口和测试。新项目可直接阅读[编译期 AOP 手册](aop-examples.md)。

## 为一组方法添加审计

在用 `hf new --preset minimal demo example.org/demo` 创建的应用中，新建 `modules/catalog/reader.go`。下面的 `ReadThrough` 调用同一实例的 `ReadOne`。两个入口都记录审计信息，只有 `ReadOne` 检查能否读取指定记录。

~~~go
package catalog

import (
	"context"
	"errors"
	"log/slog"

	"github.com/hyperf/hf/src/aspect"
)

type Reader struct{}
type read = aspect.Method[string, string]

func NewReader() *Reader { return &Reader{} }

//hyperf:weave rule 100 Read* ReadOne
func (r *Reader) audit(name string, next read) read {
	return func(ctx context.Context, key string) (string, error) {
		slog.InfoContext(ctx, "begin", "method", name)
		defer slog.InfoContext(ctx, "end", "method", name)
		return next(ctx, key)
	}
}

//hyperf:weave rule 10 ReadOne
func (r *Reader) guard(_ string, next read) read {
	return func(ctx context.Context, key string) (string, error) {
		if key == "private" {
			return "", errors.New("denied")
		}
		return next(ctx, key)
	}
}

//hyperf:weave ReadOne rules
func (r *Reader) readOne(_ context.Context, key string) (string, error) {
	return "item:" + key, nil
}

//hyperf:weave ReadThrough rules
func (r *Reader) readThrough(ctx context.Context, key string) (string, error) {
	return r.ReadOne(ctx, key)
}

//hyperf:command catalog:read
func Read(ctx context.Context, args []string, reader *Reader) (string, error) {
	if len(args) != 1 {
		return "", errors.New("expected one key")
	}
	return reader.ReadThrough(ctx, args[0])
}
~~~

在应用根目录 `demo/` 运行。

~~~sh
hf generate .
hf check .
hf describe aspects
go run . catalog:read 42
go run . catalog:read private
~~~

第一条业务命令输出 `item:42`。日志依次显示进入 `ReadThrough`、进入 `ReadOne`、退出 `ReadOne`、退出 `ReadThrough`。第二条命令报错 `denied` 并以非零状态退出。守卫没有调用 `next`，因此跳过了读取逻辑，两层审计的 `defer` 仍会执行。示例中的字符串检查仅用于演示短路。

`hf describe aspects` 会列出 `ReadOne`、`ReadThrough` 以及两条规则的声明和源码位置。要确认某个方法实际执行的切面及顺序，请检查生成的 `modules/catalog/zz_hyperf_weave.gen.go`。只需单方法示例时，可用 [`hf make aspect note`](../quick-start/generators.md) 生成一个带输入规范化逻辑的服务。

## 选择方法

在私有切面方法上使用 `//hyperf:weave rule 优先级 模式 [更多模式]`，在私有业务方法上使用 `//hyperf:weave 公开方法名 rules`。

- 匹配目标为同一接收者上显式选择 `rules` 的公开方法名，区分大小写。`*` 可以匹配零个或多个字符。`Read*` 和 `ReadOne` 同时命中时，同一条规则只执行一次。
- 优先级数值大的在外层。同优先级按包内文件名的字典序、文件内声明顺序进入。外层最先进入、最后返回。
- `Reader` 和 `*Reader` 分别匹配。业务方法接收者须为非泛型类型，方法签名为 `(context.Context, In) (Out, error)`。多个参数或结果可以组合成结构体。切面的 `aspect.Method[In, Out]` 必须和目标方法匹配。
- 规则不会自动应用到没有标记的方法或其他接收者。如果某条规则没有匹配任何入口，或选择了 `rules` 的入口没有匹配规则，生成器会报告源文件位置。

## 在内部调用时保留切面

生成器在 `modules/catalog/zz_hyperf_weave.gen.go` 里写入 `ReadOne` 和 `ReadThrough`。业务代码也要调用生成的公开方法。若将示例中的 `r.ReadOne(ctx, key)` 改为 `r.readOne(ctx, key)`，生成器会报告 `bypasses advice, use ReadOne`。该检查只覆盖本次构建选中的包源码。权限敏感的操作仍应校验真实调用者和资源归属。

共享接收者上的切面可以访问[构造时注入的服务](di.md)。每次调用的计时、跟踪信息请保存在返回函数的局部变量或 `ctx` 里。跨请求共享的可变字段需要自行同步。

## 显式声明一条调用链

若各业务方法使用的切面差别很大，也可以直接列出切面。要将上例改成显式链，移除 `audit` 和 `guard` 上两条 `rule` 声明，保留两个方法体，再分别将业务方法的声明替换为下表中的内容。

| 业务方法 | 替换声明 |
| --- | --- |
| `readOne` | `//hyperf:weave ReadOne once self.guard:10 self.audit:100` |
| `readThrough` | `//hyperf:weave ReadThrough once self.audit:100` |

`self.` 引用当前接收者的方法或已初始化的函数字段。包级切面直接写名称。显式链同优先级时按列出顺序进入。替换后重新执行 `hf generate .`，两个命令的业务行为保持一致。

## 控制委托次数

使用 `rules` 或显式链上的 `once` 时，每次调用都重新建立切面链，每一层最多委托一次。第二次调用 `next` 会得到输出类型的零值和 `aspect.ErrNextCalled`，即使第一次调用失败或触发 panic 也不会恢复次数。不要保存 `next` 留给下一次请求。

省略显式链的 `once` 时允许多次委托，应先确认业务操作可安全重复。需要手动装配时，可选用 `aspect.Bind` 绑定固定顺序的切面，或用 `aspect.BindRules` 在装配时为一个方法匹配规则。调用方须通过返回的函数进入切面链，直接调用原函数会跳过切面。

## 编译期无侵入织入（`src/aop`）

除上述落盘生成 `zz_hyperf_weave.gen.go` 的 `//hyperf:weave` 外，HF 还提供基于 Go `-toolexec` 的编译期织入包 `github.com/hyperf/hf/src/aop`：编译器在临时文件中生成入口，业务方法可以直接使用公开名称。普通函数和方法可省略上下文和末尾错误。泛型函数、泛型接收者方法、变参函数、`init` 和直接调用 `recover` 的目标不支持织入。完整 API、Hyperf 对照示例、编译后等价代码与 CLI 参数见[编译期 AOP 完整示例与 API 手册](aop-examples.md)。

- **声明方式**：支持注释指令 `//hyperf:before <Advice>`、`//hyperf:aspect <Advice>`（与 `//hyperf:route`、`//hyperf:command`、`//hyperf:provide` 共存），也支持原生 Go 声明 `var _ = aop.Bind(target, hooks...)`、`aop.BindWithContext(...)` 与包内批量匹配 `aop.Match("*Service.Get*")`。
- **切面形态**：支持强类型 `Before` / `Guard` / `Around`（`next func() (...)` 或 `next func(context.Context) (...)`）以及编译期校验的通用 `aop.Point`（4 种签名组合、`Proceed()` / `ProceedContext(ctx)`、`Arg` / `SetArg` / `Result` / `SetResult` / `Receiver`）。
- **静态与动态参数**：支持 `.With(name, constVal)`、`.WithFunc(name, func() T)`、`.WithMetaFunc(name, func(aop.Meta) T)` 与按需延迟求值类型 `aop.Lazy[T]`，全部在织入构建期做强类型校验。
- **构建与排查**：开发测试使用 `hf go run` / `hf go test` / `hf go build`；生产发布运行 `hf build` 时会自动校验并织入；使用 `hf check .` / `hf doctor .` 进行静态校验，使用 `hf aop explain`、`hf aop usages`、`hf aop preview` 查询绑定关系与预览生成入口。原生 `go test` / `go run` 不会触发编译期织入。
