# M15 · 在切面里使用注入的服务

[Hyperf AOP 文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/aop.md) · [绑定实现](../../../src/aspect/aspect.go) · [生成器](../../../src/weaving/check.go) · [生成代码的外部模块测试](../../../src/weaving/receiver_test.go)

当权限判断依赖构造函数注入的对象时，可在 `//hyperf:weave` 中使用 `self.guard`。生成器会把它解析为当前接收者的方法或字段。原有包级切面仍可按名称使用。

## 在订单模块中织入权限检查

在当前版本 `hf new` 创建的项目中，新建 `modules/receipt/service.go`。下例只允许读取编号为 `demo` 的回执，用于观察短路行为。

~~~go
package receipt

import (
    "context"
    "errors"
    "strings"

    "github.com/huangdijia/hyperf-go/src/aspect"
)

type Policy struct{ AllowedID string }
type Service struct{ policy *Policy }
type action = aspect.Method[string, string]

func NewPolicy() *Policy { return &Policy{AllowedID: "demo"} }
func NewService(p *Policy) *Service { return &Service{policy: p} }

var ErrDenied = errors.New("receipt denied")

func normalize(_ string, next action) action {
    return func(ctx context.Context, id string) (string, error) {
        return next(ctx, strings.TrimSpace(id))
    }
}

func (s *Service) guard(_ string, next action) action {
    return func(ctx context.Context, id string) (string, error) {
        if id != s.policy.AllowedID {
            return "", ErrDenied
        }
        return next(ctx, id)
    }
}

//hyperf:weave Read once self.guard:10 normalize:100
func (s *Service) read(ctx context.Context, id string) (string, error) {
    if err := ctx.Err(); err != nil {
        return "", err
    }
    return "receipt-" + id, nil
}

//hyperf:command receipt-read
func ReadCommand(ctx context.Context, args []string, s *Service) (string, error) {
    if len(args) != 1 {
        return "", errors.New("expected one receipt ID")
    }
    return s.Read(ctx, args[0])
}
~~~

在项目根目录执行以下命令。

~~~bash
hf generate .
hf check .
go run . receipt-read ' demo '
go run . receipt-read restricted
~~~

第一条业务命令输出 `receipt-demo`，第二条报错 `receipt denied` 并返回非零退出码。优先级越高越靠外，同优先级按声明顺序进入。这里先由 `normalize` 清理空白，再由 `self.guard` 查询当前实例的策略。被拒绝时不会进入 `read`。业务方法返回的错误由切面决定如何传递。需要在 panic 时也清理资源的切面可在调用 `next` 前使用 `defer`。

## 每次调用只允许委派一次

`once` 是公开方法名后的可选标志。生成代码为每次调用执行 `aspect.InvokeOnce`。每一层都有独立的委派次数限制。

- 可以短路。第一次调用 `next` 进入内层，后续调用返回输出类型的零值和 `aspect.ErrNextCalled`。并发竞争只放行一次，即使第一次调用失败或触发 panic 也不会恢复次数。
- 下一次调用 `Read` 会创建新的调用链。`once` 不跨请求去重，也不阻止调用者重试整个方法。切面应在返回前完成委派，不要保存 `next` 供以后调用。
- 省略 `once` 时沿用 `aspect.Bind`，允许切面主动多次委派。只需当前实例字段的场景也可用 `self.guard:10` 引用类型为 `aspect.Around[string, string]` 的函数字段。字段必须在使用前初始化，空值会使绑定失败。

## 生成边界

`self.` 后只能写一个 Go 标识符，复杂的依赖链放进接收者方法内。切面和业务方法要使用匹配的输入、输出类型。只支持非泛型接收者上的私有方法，签名为 `(context.Context, In) (Out, error)`。同一个服务的其他方法也应调用生成的公开入口。生成器会检查当前构建选中的源码，拒绝直接绕过入口、签名不匹配、重复切面及选择器错误。生成失败时保留上一次有效文件。

共享实例上的策略和字段需要支持并发读取。请求状态放入 `context.Context` 或本次调用的局部变量。旧离线项目使用 `once` 前需要更新内嵌的 `src/aspect` 运行时。

在框架仓库根目录运行 `go test -race -count=1 -v ./src/aspect ./src/weaving -run '^TestM15'`，可复测调用顺序、异常传播、并发重复委派和失败时的文件保护。
