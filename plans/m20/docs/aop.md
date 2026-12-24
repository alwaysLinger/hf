# M20 · 按接收者生成切面与内部调用

同一服务有多个读取入口时，在切面方法上声明一次匹配规则，再由各业务方法选择是否加入。生成器按公开方法名匹配，输出类型已检查的 Go 方法。应用调用入口时无需再次解析模式。

## 一个内部调用的例子

在当前版本创建的工程内将下列文件保存为 `modules/catalog/reader.go`。外部使用 `reader.ReadThrough(ctx, "42")`，内部调用 `r.ReadOne` 也会执行审计和访问检查。

~~~go
package catalog

import (
    "context"
    "errors"
    "log/slog"

    "github.com/huangdijia/hyperf-go/src/aspect"
)

type Reader struct{}
type read = aspect.Method[string, string]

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
~~~

在工程根目录运行 `hf generate .`，再运行 `hf check .`。生成的 `modules/catalog/zz_hyperf_weave.gen.go` 提供 `ReadThrough` 和 `ReadOne` 两个入口。若将内部调用改为 `r.readOne(ctx, key)`，生成器会报告 `bypasses advice, use ReadOne`。该检查只覆盖当前构建选中的包源码，不能替代授权检查。示例中的字符串判断仅演示拒绝路径。

## 声明约定

- `//hyperf:weave rule 优先级 模式 [更多模式]` 标在私有切面方法上。模式区分大小写，匹配完整的公开方法名，仅支持 `*` 通配。一个切面命中多个模式只执行一次。
- `//hyperf:weave PublicName rules` 标在私有业务方法上，要求非泛型接收者，签名为 `(context.Context, In) (Out, error)`。切面和业务方法须使用相同接收者类型，`T` 和 `*T` 分开匹配。共享一条规则的入口都要与该切面签名兼容。
- 数值大的优先级在外层，同优先级按当前包内文件名字典序和文件中的声明顺序。每次调用重新构造链，沿用 `aspect.InvokeOnce`，每层最多委托一次。同一实例并发时应把调用轨迹放在参数或调用上下文中。
- 没有匹配规则的 `rules` 入口、未命中任何入口的切面规则、非法模式、切面类型冲突都将导致生成失败。原有生成文件保持不变。同一条规则只要有一个模式命中即可，并不要求每个模式单独命中。
- [原来的显式链](../../m15/docs/aspects.md) 保留原顺序与委托约定。规则不会套用到显式链、未标记方法或其他类型。需要运行时绑定时仍可使用 [aspect.BindRules](../../m19/docs/di-aop.md)。此处没有 PHP 类名模式、注解扫描或运行时改写。

## 验证范围

[PHP 入口](../../../src/fixtures/m20/aop/probe.php) 先验证 Hyperf DI 版本及实际加载的代理文件，再执行固定的 [Reader](../../../src/fixtures/m20/aop/app/Reader.php)。[Go 测试](../../../src/weaving/rules_test.go) 在临时模块中生成 [Reader 的代理入口](../../../src/fixtures/m20/aop/service.go.tmpl)，并行调用同一个 Go 实例。两端比较返回字符串、错误消息和各自调用内的完整轨迹。直接读取与内部转调分别覆盖成功、短路、失败，另测不带切面的状态查询，共 7 次调用。异常仅对照消息和收尾顺序，未对照 PHP 异常类型及堆栈。测试中的拒绝分支返回 `denied`，便于与抛出异常分开判断。

在仓库根目录运行。第二条需要隔离的固定 PHP 环境，`HYPERF_PHP_HOME` 应指向其绝对路径。

~~~bash
GOWORK=off go test -race -mod=readonly -count=1 -v -run '^TestM20' ./src/weaving
GOWORK=off M20_PHP=1 go test -race -mod=readonly -count=1 -v -run '^TestM20' ./src/weaving
~~~

参考 [Hyperf v3.2.9 AOP 文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/aop.md) · [上游规则处理](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/Aspect.php) · [Go 规则生成](../../../src/weaving/rules.go)。
