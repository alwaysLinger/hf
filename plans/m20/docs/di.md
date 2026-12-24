# M20 · 生成字段注入与独立接口绑定

若服务只组合已有依赖，可以让 `hf generate` 为结构体生成构造函数。需要校验参数、获取资源或登记清理函数的服务继续使用显式构造函数。接口和实现默认共用对象。迁移依赖 Hyperf 两个缓存键的代码时，在绑定声明中加上 `separate`。

## 比较接口和实现的对象身份

在当前版本 `hf new --preset minimal` 创建的应用内，将以下代码保存到 `modules/storage/entry.go`。

~~~go
package storage

import (
    "context"
    "strconv"
)

type Store interface{ Read() string }
type Local struct{ Value string }

func (s *Local) Read() string { return s.Value }

//hyperf:bind Store separate
func NewLocal() *Local { return &Local{Value: "initial"} }

//hyperf:inject
type Reader struct {
    Service  Store  `hf:"inject"`
    Concrete *Local `hf:"inject"`
    Label    string
}

//hyperf:command store:shared
func Shared(_ context.Context, _ []string, r *Reader) (string, error) {
    return strconv.FormatBool(r.Service == r.Concrete), nil
}
~~~

在应用根目录运行以下命令。

~~~sh
hf generate .
hf check .
hf explain store:shared
go run . store:shared
~~~

首次输出 `false`。去掉 `separate` 后重新运行这组命令，输出变为 `true`。两次装配都将 `Reader.Label` 留为空字符串。可在 `wired/zz_hyperf.gen.go` 中检查生成的 `&storage.Reader{…}`，实际包别名由生成器分配。

## 选取依赖

- 仅扫描应用 `modules/` 下的包及显式引入的 [外部组件](../../m15/docs/README.md)。`//hyperf:inject` 用于导出的非泛型结构体声明，生成一个容器共享的 `*T`。至少一个字段要标记 `hf:"inject"`。同一类型再提供 `NewT() *T` 会产生重复绑定。
- 字段须显式命名、导出，并使用指针或非空接口类型。只写字段标签不会注册服务。嵌入字段、私有字段、标量、空接口、错误标签和重复的 `hf` 标签在该类型启用注入后会导致生成失败。这里没有可选注入、按字符串指定实现或构造后覆盖已有字段。
- 字段、构造参数和入口参数使用同一套依赖选择规则。精确匹配已绑定的接口优先，其余按可赋值类型选择优先级最高的候选，同分则报歧义。接口别名可指向外部组件内部包公开的接口类型，生成代码通过绑定所在包的公开别名引用它。
- 共享服务要使用调用级对象时，字段声明为 `*di.Scoped[*Request]`，在调用期间通过 `Get(ctx)` 取值。直接注入只在调用内有效的 `*Request` 会报错。对惰性服务使用 `*di.Lazy[*Cache]`，首次 `Get()` 时才构造缓存。

## 缓存键、构造顺序和释放

`//hyperf:bind Store` 生成 `di.Bind`。`//hyperf:bind Store separate` 生成 [di.BindSeparate](../../../src/di/bind.go)，要求应用运行时已提供该函数。显式独立绑定只影响该接口及其类型别名，其他可由同一实现满足的接口仍按正常规则解析。

独立绑定会在启动时调用两次构造函数，两个根对象通过 `Get` 取到的共享依赖仍然相同。工厂主动返回同一指针时，独立缓存也会指向同一对象。连接池等昂贵资源若需共用，应保留默认绑定。参见 [M19 的缓存与释放语义](../../m19/docs/di-aop.md)。

资源构造函数应为每次获取返回对应的释放函数，启动失败时回滚，正常关闭时逆序释放。某个释放函数触发 `panic(error)` 时，容器仍会执行剩余释放函数，调用方可通过 `errors.Is` 在返回错误中查找原始原因。见 [回滚测试](../../../src/di/separate_test.go)。

`wired/manifest.json` 的 `construction` 按依赖在前排列构造声明，同一工厂只列一次。独立绑定有 `"separate": true`，`inputs` 和 `hf explain` 会标出使用独立接口键的边和注入字段名。旧绑定的生成格式不变。

## 验证

在仓库根目录运行 [编译器集成测试](../../../src/internal/compiler/inject_test.go)。

~~~sh
GOWORK=off go test -race -mod=readonly -count=1 -v -run '^TestM20(Injection|CleanupCause)' ./src/internal/compiler ./src/di
~~~

测试临时创建宿主和外部组件两个 Go 模块，分别生成、检查、编译并运行两种绑定。覆盖外部接口别名、显式绑定与优先级、惰性构造、两次命令的作用域、失败回滚和重复关闭。另验证循环、重复注册、错误捕获调用级服务、缺失依赖、同优先级歧义均保留先前的生成代码和清单。

参考 [Hyperf v3.2.9 依赖注入文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/di.md) · [Inject 注解](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Annotation/Inject.php) · [字段检查](../../../src/internal/compiler/inject.go) · [依赖图](../../../src/internal/compiler/resolve.go)。
