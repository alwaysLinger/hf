# 面向切面编程

[开发手册](../README.md) · [依赖注入](di.md) · [调用上下文](context.md)

切面把审计、参数规范化等横跨多个方法的逻辑放到业务方法外层。HF 提供两种织入方式，可以按目标逐步采用。

| 需求 | 声明与构建方式 |
| --- | --- |
| 保留原生 Go 测试和构建流程 | 使用 `src/aspect` 和 `//hyperf:weave`。运行 `hf generate .` 生成公开方法，提交对应包装文件 |
| 直接增强已有函数或方法，按签名改参、读取注解或修改结果 | 使用 `src/aop`。通过 `hf go test`、`hf go run` 和 `hf build` 织入。`Around` 可短路、委托一次或[串行多次委托](#多次调用下游) |

两个示例可以独立运行。

- 生成公开方法时，从[为一组方法添加审计](#为一组方法添加审计)开始。
- 保留已有方法时，直接看[编译期切面示例](#为已有方法添加编译期切面)、[调整切面行为](#调整编译期切面的行为)或[生成与排查](#生成预览与排查)。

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

//hyperf:command catalog read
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
go run . catalog read 42
go run . catalog read private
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

## 为已有方法添加编译期切面

假设已有一个 `Reader.Read` 方法。调用方传入 `" 42 "` 时，希望读取 `42`。传入 `" private "` 时，希望拒绝访问，同时记下这次失败。下面用三个切面实现，业务方法仍然只负责读取。

在支持 `hf go` 的 HF 版本中，用 `hf new --preset minimal demo example.org/demo` 创建应用，进入 `demo/`。已有应用可直接从新建文件开始。如果应用里已有上面的 `catalog` 示例，请改用 `hf go run . catalog read 42` 运行旧命令。两个命令共享应用入口，启动时都会初始化下文受 `aop.Require` 保护的包。

### 声明目标和切面

新建 `modules/files/reader.go`。这里用拼接字符串模拟读取，用固定键演示拒绝访问。实际授权应根据调用者身份和资源归属判断。

~~~go
package files

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/hyperf/hf/src/aop"
)

type Reader struct{}

func NewReader() *Reader { return &Reader{} }

func (*Reader) Read(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "file:" + key, nil
}

func trim(key *string) { *key = strings.TrimSpace(*key) }

var ErrDenied = errors.New("denied")

func guard(key string) error {
	if key == "" || key == "private" {
		return ErrDenied
	}
	return nil
}

func audit(ctx context.Context, p aop.Point, event string) error {
	err := p.Proceed()
	slog.InfoContext(ctx, event, "method", p.Meta().Method, "err", err)
	return err
}

var _ = aop.BindWithContext((*Reader).Read,
	aop.Around(audit, 100).With("event", "file.read"),
)

var _ = aop.Require(aop.Bind((*Reader).Read,
	aop.Before(trim, 80),
	aop.Before(guard, 60),
))

//hyperf:command files read
func ReadFile(ctx context.Context, args []string, reader *Reader) (string, error) {
	if len(args) != 1 {
		return "", errors.New("expected one key")
	}
	return reader.Read(ctx, args[0])
}
~~~

`aop.Bind` 放在目标所在包的顶层，使用 `var _ = ...` 声明。目标方法写成方法表达式 `(*Reader).Read`，不要传入已绑定实例的 `reader.Read`。包级函数直接传函数名。切面可以用本包函数、其他包的导出函数或[实例方法](#用实例方法组合切面)。

普通 `Bind` 允许目标省略上下文或末尾的 `error`，具体要求取决于各个切面的签名。`BindWithContext` 要求所有命中目标的首参都是 `context.Context`。

同一目标的多个绑定按优先级从大到小进入，默认优先级为 0。同优先级按编译输入中的声明顺序进入。返回时按相反顺序退出。这里把审计放在最外层，确保守卫拒绝访问时也能记录错误。

| 优先级 | 切面 | 执行过程 |
| --- | --- | --- |
| 100 | `audit` | `p.Proceed()` 调用内层，返回后记录方法名和错误。用 `return err` 将拒绝原因交给调用者 |
| 80 | `trim` | 按业务参数名 `key` 绑定。`*string` 让切面可以改写本次调用的参数，后续各层看到清理后的值 |
| 60 | `guard` | 返回 `error` 的 `Before` 就是守卫。返回 `nil` 才会进入业务方法，返回错误时业务结果为零值 |

`aop.Require` 保护它包住的绑定。普通 `go build` 可能编译成功，但未织入的程序在初始化这个包时会 panic。没有保护的绑定则会被原生 Go 跳过。请同时调整本地、IDE、CI 和发布流程的入口。

### 运行并核对执行顺序

在应用根目录执行。这里的 `hf generate .` 为新命令和构造函数生成装配。编译期切面在 `hf go` 或 `hf build` 编译时织入，默认只修改临时编译输入。

~~~sh
hf generate .
hf check .
hf aop explain ./modules/files Reader.Read
hf go run . files read " 42 "
~~~

`explain` 应依次列出 `100 point audit`、`80 before trim` 和 `60 guard guard`，还能看到参数来源、切面定义和绑定位置。第一条业务命令返回 `file:42`，审计日志含 `file.read method=Read err=<nil>`。

再单独运行拒绝用例。保留引号中的空格，才能验证守卫收到的是清理后的键。

~~~sh
hf go run . files read " private "
~~~

命令输出 `denied` 并以非零状态退出。日志含 `file.read method=Read err=denied`。如果把守卫放到 `trim` 之前，带空格的键会绕过本例的检查。

### 用测试固定成功和拒绝行为

新建 `modules/files/reader_test.go`。直接调用公开方法即可覆盖整个切面链。

~~~go
package files

import (
	"errors"
	"testing"
)

func TestRead(t *testing.T) {
	r := NewReader()
	got, err := r.Read(t.Context(), " 42 ")
	if got != "file:42" || err != nil {
		t.Fatalf("read: got %q, %v", got, err)
	}
	got, err = r.Read(t.Context(), " private ")
	if got != "" || !errors.Is(err, ErrDenied) {
		t.Fatalf("guard: got %q, %v", got, err)
	}
}
~~~

~~~sh
hf go test -race -count=1 ./modules/files
hf build .
./dist/app files read " 42 "
~~~

测试应通过，发布产物也应返回 `file:42`。需要验证防漏保护时，单独执行 `go test -count=1 ./modules/files`，预期出现 `required binding was not woven`。

## 调整编译期切面的行为

以下写法分别从上面的 `modules/files/reader.go` 出发。每次改完可用 `hf aop explain ./modules/files Reader.Read` 查看实际绑定，再运行 `hf go test ./modules/files`。

### 区分请求上下文和业务参数

强类型 Before 和 After 先按名称匹配业务参数，再检查类型。同名但类型不兼容时，织入检查会报错。找不到同名业务参数时，`context.Context` 形参会接收目标声明的首参上下文。每个切面最多自动接收一次。

例如，目标为 `Save[T any](ctx context.Context, data T)`，绑定到 `Save[context.Context]` 时，两个值可能不同。

| 切面形参 | 实际收到的值 |
| --- | --- |
| `data context.Context` | 业务参数 `data` |
| `c context.Context` | 请求上下文 `ctx` |
| `c, data context.Context` | 依次为 `ctx` 和 `data` |

三种 Point 前的 `context.Context` 都接收当前层的上下文。目标首参声明为 `context.Context` 时从该参数开始传递，其他情况从 `context.Background()` 开始。需要确保目标接受请求上下文时用 `aop.BindWithContext`。

用 Point 按参数名读写时，首参也遵循同一规则。上例用 `aop.Arg[context.Context](p, "ctx")` 读取请求上下文，用 `aop.Arg[context.Context](p, "data")` 读取业务值。如果首参叫 `request`，就用 `"request"`。未命名的参数和框架提供的默认上下文没有可供读写的参数名。

### 用实例方法组合切面

在 `modules/files/reader.go` 末尾追加以下代码。优先级 70 让检查在 `trim` 之后执行。

~~~go
type readPolicy struct{ blocked string }

func (r *readPolicy) Before(ctx context.Context, p aop.BeforePoint) error {
	key, _ := aop.Arg[string](p, "key")
	if key == r.blocked {
		return ErrDenied
	}
	return ctx.Err()
}

func (r *readPolicy) After(ctx context.Context, p aop.AfterPoint) {
	slog.InfoContext(ctx, "read.done", "err", aop.Error(p))
}

var access = &readPolicy{blocked: "blocked"}
var _ = aop.Bind((*Reader).Read, aop.Use(access, 70))
~~~

运行 `hf go run . files read " blocked "` 应看到 `read.done err=denied`，命令以非零状态退出。改用 `" 42 "` 应返回 `file:42`。

`aop.Use` 接收具体类型的实例，可用整数常量指定优先级。实例须至少提供下列方法之一。HF 会检查所有同名方法，签名不符时在织入阶段报错。

| 方法 | 参数 | 返回值 |
| --- | --- | --- |
| `Before` | `context.Context, aop.BeforePoint` | 无或 `error` |
| `Around` | `context.Context, aop.Point` | 无或 `error` |
| `After` | `context.Context, aop.AfterPoint` | 无 |

切面返回 `error` 时，目标也须以 `error` 结尾。每次进入一组切面，先注册 `After`，再执行 `Before`、`Around`。即使 `Before` 拒绝调用或下游 panic，已注册的 `After` 仍会执行。本组 `Around` 多次委托只会重复进入下游，本组的 `Before` 和 `After` 各执行一次。

只想绑定一个方法时，可将 `aop.Use(access, 70)` 换成 `aop.Before(access.Before, 70)`。显式绑定的方法值与包级切面函数遵循相同的签名规则，也可用自定义方法名。

包初始化时，显式方法值按 Go 规则捕获接收者，`Use` 保存传入的值或指针。含指针接收者时请给 `Use` 传指针。重新赋值 `access` 不会替换已绑定的实例。共享的可变字段需要自行同步。

### 就近标注单个方法

只想在方法旁标注审计时，删除原先包含 `audit` 的整段 `var _ = aop.BindWithContext(...)`，保留 `audit` 函数和受 `Require` 保护的绑定。在 `Read` 的声明正上方添加一行。

~~~go
//hyperf:aspect audit priority=100 event="file.read"
~~~

`//hyperf:aspect` 对应环绕切面，`//hyperf:before` 对应前置切面或守卫。例如 `//hyperf:before trim priority=80` 与 `aop.Before(trim, 80)` 的作用相同。对同一个切面只选一种写法，避免重复执行。指令可以和 `//hyperf:route`、`//hyperf:command`、`//hyperf:provide` 一起标在目标上。选项支持常量字面量，需要动态值或防漏保护时使用 Go 声明。

### 在方法退出时执行 After

如果只需在退出时做一次记录，可以在上面的 `modules/files/reader.go` 中追加以下代码。

~~~go
func finished(ctx context.Context, key string) {
	slog.InfoContext(ctx, "read finished", "key_length", len(key))
}

var _ = aop.Bind((*Reader).Read, aop.After(finished, 70))
~~~

优先级 70 位于 trim 和 guard 之间。用 `hf run files read " 42 "` 调用时，日志中的长度为 2。用 `hf run files read private` 调用时，guard 拒绝请求，已经进入的 After 仍会执行。将优先级降到 50，guard 拒绝时就不会进入这一层。

After 函数没有返回值。生成的 Go 代码用 `defer` 在退出时读取当时的参数，多个 After 逆序执行。下游发生 panic 时，已进入的 After 仍会执行，原 panic 继续传播。

### 按阶段读写参数和结果

Before 和 After 可以直接绑定业务参数，也可接收各自的 Point。Around 统一使用 `aop.Point` 控制委托。

| 切面 | 形参类型 | 能做什么 |
| --- | --- | --- |
| Before | `aop.BeforePoint` | 用 `SetArg` 改入参。目标以 `error` 结尾时可返回错误拒绝调用 |
| After | `aop.AfterPoint` | 用 `SetValue` 或 `SetResult` 改本轮已有的业务结果，保留原错误 |
| Around | `aop.Point` | 读写入参和结果，控制委托、短路、重试及错误处理 |

三者都能用 `p.Meta()`、`aop.Arg`、`aop.Receiver` 和 `aop.Annotation`。Go 编译器检查操作权限，例如不能把 `BeforePoint` 传给 `SetValue`。HF 织入时检查参数名、结果下标和类型。

在 `modules/files/reader.go` 末尾追加以下代码。先去掉键名开头的 `@`，再执行守卫。读取成功后去掉展示名的 `.txt` 后缀。

~~~go
func normalizeKey(p aop.BeforePoint) {
	if key, ok := aop.Arg[string](p, "key"); ok {
		aop.SetArg(p, "key", strings.TrimPrefix(key, "@"))
	}
}

func formatRead(p aop.AfterPoint) {
	if value, ok := aop.Value[string](p); ok && aop.Error(p) == nil {
		aop.SetValue(p, strings.TrimSuffix(value, ".txt"))
	}
}

var _ = aop.Bind((*Reader).Read,
	aop.Before(normalizeKey, 75),
	aop.After(formatRead, 70),
)
~~~

运行 `hf go run . files read " @DEMO.txt "` 应得到 `file:DEMO`。换成 `" @private "` 应得到 `denied`。此时守卫返回了错误，`formatRead` 仍会执行，`Value` 的 `ok` 为假。

`AfterPoint.Returned()` 表示下游是否正常返回，包括返回错误或守卫拒绝。panic 正在传播时为假。要区分零值和缺失结果，检查 `Value` 或 `Result` 的 `ok`。下游实际返回 `("", err)` 时空字符串仍可改写。试图补写缺失结果会得到 `aop.ErrMissingResult`。

目标返回 `([]User, int64, error)` 时，用 `aop.Result[[]User](p, 0)` 和 `aop.Result[int64](p, 1)` 分别确认结果存在，再调用 `aop.SetResult(p, 0, users)` 和 `aop.SetResult(p, 1, int64(len(users)))`。只改一项即可保留另一项。末尾的 `error` 不占下标。

### 按需生成切面参数

`.With("event", "file.read")` 按切面形参名传入常量。若多个方法共用审计，可将 `audit` 函数和它的绑定替换为下面的代码，根据目标名称生成事件名。

~~~go
func eventName(m aop.Meta) string { return "file." + m.Method }

func audit(ctx context.Context, p aop.Point, event aop.Lazy[string]) error {
	err := p.Proceed()
	slog.InfoContext(ctx, event.Get(), "method", p.Meta().Method, "err", err)
	return err
}

var _ = aop.BindWithContext((*Reader).Read,
	aop.Around(audit, 100).WithMetaFunc("event", eventName),
)
~~~

此时日志中的事件名变为 `file.Read`。不需要目标信息时可以用 `.WithFunc("event", fn)`，其中 `fn` 的签名为 `func() string`。形参写成 `string` 会在进入切面时求值，写成 `aop.Lazy[string]` 则在每次 `Get()` 时调用提供者。要复用同一次求值的结果，请保存在局部变量中。选项名不能与目标业务参数名冲突。

如果使用 `.WithFunc("x", makeX()).WithFunc("y", makeY())`，包初始化时先调用 `makeX()`，再调用 `makeY()`，各一次。即使切面把形参写成 `(y, x string)`，创建两个提供函数的顺序也不变。它们返回的函数仍按上面的规则在调用时求值。`WithMetaFunc` 遵循相同的初始化顺序。

### 给下游设置超时

在导入列表中加入 `"time"`，将以下代码追加到文件末尾。守卫通过后才开始计时。

~~~go
func limit(ctx context.Context, p aop.Point) error {
	child, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := aop.SetArg(p, "ctx", child); err != nil {
		return err
	}
	return p.Proceed()
}

var _ = aop.Bind((*Reader).Read, aop.Around(limit, 40))
~~~

`SetArg` 修改本层传给下游的参数。此后每次 `p.Proceed()` 都使用 `child`，切面自己的局部形参 `ctx` 仍是进入时的值。下游需要主动响应取消。

只想为某一次尝试设置超时时，可以直接调用 `p.ProceedContext(child)`。它保留本层的参数，下一次 `p.Proceed()` 仍使用本层最近一次写入的值。

### 用 Point 读取参数并提前返回

需要在多种签名间复用逻辑时，可以通过 `aop.Point` 访问本次调用。切面可以在 `Point` 之前接收 `context.Context`，也可以选择返回 `error`。无返回值的切面默认保留下游错误。有错误返回值的切面要透传下游错误时，应像 `audit` 一样返回 `Proceed` 的执行结果。

将以下代码追加到文件末尾，用固定键模拟缓存命中。缓存切面的优先级低于守卫，让缓存命中也经过权限检查。

~~~go
func sample(p aop.Point) error {
	key, ok := aop.Arg[string](p, "key")
	if !ok {
		return aop.ErrBinding
	}
	if key == "sample" {
		return aop.Return(p, "cached:sample", nil)
	}
	return p.Proceed()
}

var _ = aop.Bind((*Reader).Read, aop.Around(sample, 40))
~~~

运行 `hf go run . files read " sample "` 应得到 `cached:sample`。命中时 `aop.Return` 写入业务值和错误，外层的 Go `return` 结束切面。未命中时 `p.Proceed()` 继续调用业务方法。

| 需要做什么 | 写法与约束 |
| --- | --- |
| 读取目标信息和接收者 | `p.Meta().Method` 获取方法名。`r, ok := aop.Receiver[*Reader](p)` 获取当前实例，使用前检查 `ok` |
| 改写参数 | 在委托前调用 `aop.SetArg(p, "key", value)` 并检查错误。开始委托后会返回 `aop.ErrStarted` |
| 替换上下文 | `p.ProceedContext(child)` 将新上下文传给本轮下游。目标没有首参上下文时，只有下游切面接收它，业务签名保持不变。随后调用 `p.Proceed()` 使用本层当前的上下文，包括 `SetArg` 写入的值 |
| 修改成功结果 | 委托成功后用 `v, ok := aop.Value[string](p)` 读取唯一业务值，再用 `aop.SetValue(p, v)` 写回。多值用 `aop.Result[T](p, index)` 和 `aop.SetResult(p, index, v)`，从 0 开始，末尾的 `error` 不占序号 |
| 处理错误 | `aop.Error(p)` 读取当前错误。委托后可用 `aop.SetError(p, err)` 覆盖或 `aop.ClearError(p)` 清除。切面显式返回的非空错误优先。成功返回前必须写齐业务结果，否则会得到 `aop.ErrMissingResult` |

参数名和结果下标须是编译期常量，读写类型须与目标签名匹配。只在当前切面内同步操作 `p`，不要保存它、传给辅助函数或交给 goroutine。需要异步处理时先取出所需数据。

### 批量匹配、排除目标和覆盖注解

如果多个读取入口需要不同的审计事件，可以用 Go 类型描述配置。删除原示例的 `audit` 函数和它的 `BindWithContext` 声明，保留清理和守卫的绑定，再追加以下代码。

~~~go
func (r *Reader) ReadLatest(ctx context.Context) (string, error) {
	return r.Read(ctx, "42")
}

func (*Reader) ReadHealth() bool { return true }

type Audit struct{ Event string }

func record(ctx context.Context, p aop.Point, cfg Audit) error {
	err := p.Proceed()
	slog.InfoContext(ctx, cfg.Event, "method", p.Meta().Method, "err", err)
	return err
}

var policy = aop.Annotate[Audit](aop.Around(record, 100))

var _ = aop.BindWithContext(
	aop.Match("Reader.Read*").Exclude("Reader.ReadHealth"),
	policy.With(Audit{Event: "file.lookup"}),
)

var _ = aop.Bind((*Reader).Read, policy.With(Audit{Event: "file.read"}))
~~~

运行以下命令检查匹配结果。

~~~sh
hf aop usages ./modules/files Audit
hf aop explain ./modules/files Reader.Read
hf aop explain ./modules/files Reader.ReadLatest
~~~

- `Read` 的显式 `Audit` 覆盖批量默认值，事件为 `file.read`，同一次调用只执行一次 `record`。同一级别重复绑定同类型注解会报错。
- `ReadLatest` 使用默认事件 `file.lookup`。它内部又调用 `Read`，因此先看到内层的 `file.read`，再看到外层的 `file.lookup`。
- `ReadHealth` 在检查签名前已被排除，无需接受上下文。`Exclude` 只影响当前 `Match`，其他独立绑定仍然有效。

`Match` 只搜索当前包。`Reader.Read*` 匹配方法，`Read*` 只匹配包级函数。每个模式都必须命中，每个排除模式都必须匹配原集合中的目标，最终至少保留一个目标。如果只想附加元数据，可在绑定中加入 `aop.Tag(...)`，由已有切面用 `aop.Annotation[T](p)` 读取。标签本身不会增加切面。只有 Tag 的目标可用 explain 和 usages 查看，preview 只显示有实际切面的目标。显式 Tag 不能替换有切面的批量注解，修改默认值请用同一规格的 With。BindWithContext 对所有匹配目标有效，显式覆盖不会放宽它的约束。

外层 Point 直接遇到 Guard 拒绝时，业务结果尚未写入。若要把拒绝转换为成功，需同时提供业务结果，单独 ClearError 会得到 `aop.ErrMissingResult`。业务方法实际返回零值和错误时，外层仍能读取该零值。只有业务明确接受这个值时才能清除错误。

## 可变参数与泛型

切入 `func MGet(keys ...string)` 时，公开签名仍是 `...string`。在切面中按 `[]string` 接收 `keys`，用 `*[]string` 可以替换切片。Point 对应 `aop.Arg[[]string](p, "keys")` 和 `aop.SetArg(p, "keys", keys)`。省略实参得到 nil，展开非 nil 空切片仍是非 nil 空切片。展开已有切片会共享底层数组，修改元素也会影响调用方。切面自身不能声明可变参数。

下面的示例可以放到已有 HF 应用的 `modules/batch/first.go`。它对每个类型实例执行同一条空批次校验。

~~~go
package batch

import (
	"errors"

	"github.com/hyperf/hf/src/aop"
)

var ErrEmpty = errors.New("empty batch")

func CheckItems[E any](p aop.Point) error {
	items, ok := aop.Arg[[]E](p, "items")
	if !ok {
		return aop.ErrBinding
	}
	if len(items) == 0 {
		return ErrEmpty
	}
	return p.Proceed()
}

//hyperf:aspect CheckItems
func First[T any](items ...T) (T, error) {
	var first T
	if len(items) != 0 {
		first = items[0]
	}
	return first, nil
}
~~~

运行 `hf aop explain ./modules/batch First` 核对切面和参数，再用 `hf aop preview ./modules/batch First` 查看转发。织入后 `First(7, 8)` 返回 `7, nil`，`First[string]()` 返回空字符串和 `ErrEmpty`。裸 Go 构建会跳过指令，空批次返回类型零值和 nil。需要强制校验的项目应在构建流程运行织入测试。

- **选择声明**。通用的非泛型切面可以用 `aop.Bind(aop.Match("First", "Repository.Find"), aop.Before(Observe))` 绑定。两个名称都须存在于当前包。Match 按整个泛型声明织入。指定类型实参时用[实例绑定](#只切入一个泛型实例)。
- **使用类型参数**。切面自身需要类型参数时，在目标上用 `//hyperf:before` 或 `//hyperf:aspect` 引用泛型函数。类型参数按目标函数或接收者上的声明顺序对应，名称可以不同，数量必须相同。目标约束必须满足切面约束。使用具名类型参数，避免遮蔽切面、选项提供者、接收者约束及生成代码需要的预声明标识符。
- **生成模板**。`hf aop gen` 为没有指定类型实参的泛型目标生成精确的 Match，模板只列出不依赖类型参数的字段。需要在切面中引用目标的类型参数时，请使用上述指令。
- **衡量分配**。对于 `f(1, 2)`，在 Point 中读取 `xs` 后用 `SetArg` 写回 `xs[1:]`，可能使编译器在堆上分配底层数组。性能敏感的代码可以用 `func Trim(xs *[]int) { *xs = (*xs)[1:] }` 作为 Before，或在循环外准备好切片再用 `f(xs...)` 展开。请分别在实际调用形态下运行 `-benchmem`。

## 只切入一个泛型实例

在已有 HF 应用中创建 `modules/lookup/load.go`。下面的切面只作用于 `Load[int]`。读到 `ErrBusy` 且上下文未取消时再读一次。`Load[string]` 始终只读一次。使用与项目 `src/aop` 同版本的 hf。

~~~go
package lookup

import (
	"context"
	"errors"

	"github.com/hyperf/hf/src/aop"
)

var ErrBusy = errors.New("busy")

func Load[T any](ctx context.Context, read func() (T, error)) (T, error) {
	return read()
}

func retry(ctx context.Context, p aop.Point) error {
	err := p.Proceed()
	if !errors.Is(err, ErrBusy) || ctx.Err() != nil {
		return err
	}
	return p.Proceed()
}

var _ = aop.Require(aop.Bind(Load[int], aop.Around(retry)))
~~~

~~~sh
hf aop explain ./modules/lookup 'Load[int]'
hf aop usages ./modules/lookup retry
hf aop preview ./modules/lookup 'Load[int]'
hf test ./modules/lookup
~~~

`explain` 列出 `Load[int]` 的切面 `retry` 和绑定位置。查 `Load` 可以同时看到声明及已绑定实例。只使用 Match 或指令时，请直接查声明名。按实例查询只列出单独绑定过的类型。多个实例共用同一个 Go 入口，`preview` 展示整个分派过程。命令行中用引号保护方括号。

- 方法用 `aop.Bind((*Repository[User]).Find, aop.Before(check))`。查询使用 `'Repository[User].Find'`。函数值、方法值、经接口调用和泛型转发都经过同一入口。绑定时使用方法表达式。
- 按整组 Go 类型实参匹配。`type ID = int` 命中上例，`type ID int` 不命中。声明上的切面对所有实例生效，命中时合并两组切面，统一按优先级执行，同一切面重复绑定会报错。
- 参数和结果的角色按声明确定。`func F[T any](x T) T` 的 `F[error]` 仍有一个业务结果，`F[context.Context]` 中的 `x` 仍是业务参数。强类型 Before 和 After 用 `x context.Context` 读取值，用 `x *context.Context` 接收地址。
- `hf aop gen --dry-run --kind before --name ObserveInt ./modules/lookup 'Load[int]'` 会生成具体绑定。为不同实例生成同类切面时用 `--name` 区分函数名。
- `explain`、`preview` 和 `gen` 都接受 `usages` 列出的泛型实例全名。类型实参可以用当前构建文件里的导入名。例如，目标包中有 `import web "net/http"` 时，可写 `'Save[*web.Request]'`。同一个表达式在不同文件中指向不同实例时，命令会列出冲突文件。请给导入设置不同别名，或定义一个明确的包级类型别名。

## 多次调用下游

`aop.Around` 和 `//hyperf:aspect` 都由切面决定调用次数。缓存命中时可直接返回，普通请求可委托一次，也可以根据结果再次委托。上例用 `p.Proceed()` 实现一次重试。

- 每次调用 `p.Proceed()` 或 `p.ProceedContext(child)` 都重新进入下游。内层没有短路时才执行原函数。外层不会重跑，多层重试的次数会相乘。
- `Point` 只能在当前切面同步使用。上轮未结束就再次委托会返回 `aop.ErrProceedInProgress`，切面退出后再委托会返回 `aop.ErrExpired`。
- 每轮从当前外层参数的浅拷贝开始。`SetArg` 只能在首次委托前调用。替换的上下文只对当轮生效。指针指向的数据、切片底层数组和外部写入仍会保留。
- Point 只保留最近一轮的结果与错误，需要比较时先保存旧值。下游拒绝调用或发生 panic 时，不会把上轮结果当成当轮结果。panic 按 Go 规则传播。
- 框架不会自动重试或回滚。仅对可安全重复的操作重试，设置次数上限，检查取消和错误类型。对需要强制织入的绑定保留 `aop.Require`。直接运行未织入的程序会在包初始化时报错。

## 在应用中为其他包添加切面

有两种跨包用法。能改目标包时，直接在包内用 `aop.Bind` 引用其他包导出的切面。需要保持目标源码原样时，在消费项目的 `.hf/aop/<完整导入路径>/bind.go` 写绑定。启用 go.work 时，由 go.work 所在目录统一提供 `.hf/aop`，应用和兄弟模块使用相同的选择规则。普通依赖不会自动成为织入目标。`hf run` 和 `hf dev` 默认忽略父级工作区，需要时显式指定 `GOWORK`。

例如，应用已依赖 `github.com/cespare/xxhash/v2` v2.3.0，并能导入 HF 的 `src/aop`。在 `.hf/aop/github.com/cespare/xxhash/v2/bind.go` 写下以下内容。首行让这个文件在声明了较早 Go 版本的依赖中也能使用泛型。

~~~go
//go:build go1.26

package xxhash

import "github.com/hyperf/hf/src/aop"

func hfNormalize(s *string) {
	if *s == "1" {
		*s = "2"
	}
}

var _ = aop.Bind(Sum64String, aop.Before(hfNormalize))
~~~

~~~sh
hf aop explain github.com/cespare/xxhash/v2 Sum64String
hf aop preview github.com/cespare/xxhash/v2 Sum64String
hf test -count=1 ./...
~~~

在业务包增加回归断言，确认 `xxhash.Sum64String("1") == xxhash.Sum64String("2")`。这个示例用于验证入参修改，请勿用于真实哈希计算。用相同方式可以匹配未导出的函数、具体类型的方法和包内调用。绑定文件的包名要与目标一致。可导入独立的切面包，但不能让它再依赖目标包。普通 Go 的循环导入和 internal 可见性规则仍然有效。

- `bind.go` 是编译时额外加入目标包的源码。它遵守自身的构建标签。请只放绑定及必要的辅助函数。每个目标包只接受一份文件，不支持标准库、HF AOP 运行时或路径通配符。批量选择函数用 `aop.Match`。
- 先在应用的正常依赖图中保留所需模块。`go mod tidy` 不扫描隐藏目录。HF 不会自动为绑定安装依赖。升级依赖后应重新验证签名、实参名和匹配范围。
- HF 保持 Go 模块缓存只读。具备版本和校验和的依赖会在系统用户缓存的 `hf/aop/v1` 下复用完整源码副本。每轮校验副本内容，绑定和模块替换仍按构建隔离。校验失败、信息不足或缓存目录不可用时使用临时副本。需要回收空间时，先等相关构建结束，再清理这个子目录。下次构建会重建副本。
- `go version -m` 可能显示本地替换路径。需要固定构建信息时使用固定的本地 replace。缓存模块增强不能与 `-modfile` 同用。对于嵌入字段提升的方法要选择实际声明，例如 go-redis v9.17.3 的 `cmdable.MGet`。
- 原生 Go 工具不读取 `.hf/aop`。只写在这里的 `aop.Require` 也不会在裸构建时执行。关键策略须在正常源码中设置保护并用实际产物验证行为。快照命令只改主模块源码，不写依赖。

## 生成、预览与排查

以下命令在应用根目录运行，目标选择器写作 `Reader.Read`，省略 Go 方法表达式里的括号和星号。

~~~sh
hf aop usages ./modules/files guard
hf aop preview ./modules/files Reader.Read
hf aop gen --dry-run --kind around --name Trace ./modules/files Reader.Read
~~~

`usages` 反查守卫绑定到哪些目标，`preview` 显示生成的入口和抽出的业务函数体。`gen` 根据目标签名生成切面模板，可选 `before`、`after`、`guard`、`around` 和 `point`。后两者用 Point 委托，`point` 还演示如何读取接收者、参数和结果。去掉 `--dry-run` 后会创建 `modules/files/aop_Trace_hook.go`，其中包含切面函数和绑定，遇到同名符号或现有文件会报错。生成的切面保留目标文件的构建标签和文件名中的系统、架构条件。

如需在源码中保留可阅读的织入预览，可按需执行下面的命令。快照只是注释，不能让原生 Go 构建执行切面。

~~~sh
hf aop sync ./modules/files
hf aop sync --check ./modules/files
hf aop clean ./modules/files
~~~

`sync` 写入快照，`sync --check` 只检查是否过期，`clean` 移除快照。省略包路径时三者默认选择 `./...`。

| 现象 | 检查方法 |
| --- | --- |
| `hf describe aspects` 看不到目标 | 该命令列出 `weave` 声明。编译期绑定用 `hf aop explain` 查询 |
| 业务结果没有变化或出现 `required binding was not woven` | 核对实际运行的测试和构建命令。使用 `hf go test`、`hf go run`、`hf go build` 或 `hf build` |
| 改名后无法编译 | 核对 `Match` 模式、切面形参名和 `Arg` 的常量名。守卫和返回 `error` 的 Point 切面要求目标以 `error` 结尾 |
| 批量绑定出现签名错误 | 检查命中集合，缩小模式或排除不兼容的目标。泛型声明使用 Match 或指令，变参按切片绑定。`init` 和直接调用 `recover` 的目标不支持织入 |

更多签名组合、跨包复用和生成代码示例见[编译期 AOP 完整示例与 API 手册](aop-examples.md)。已有 `//hyperf:weave` 项目可按[迁移指南](aop-migration.md)逐个切换目标。
