# 从 weave 迁移到编译期 AOP

[开发手册](../README.md) · [原有 Reader 示例](aop.md) · [编译期 AOP 手册](aop-examples.md)

以下步骤保留 `Reader.ReadThrough`、`Reader.ReadOne` 和 `catalog read` 命令。先确认本地、CI 和发布环境都能运行相同版本的 hf。请同时升级项目的 `src/aop`。旧版 hf 或旧运行时仍可能限制每层只能委托一次。迁移带 `once` 的旧切面时，检查每条分支、循环和 defer。`aop.Around` 的第二次串行委托会[再次执行下游](aop.md#多次调用下游)。只应执行一次的写操作需由切面保证只委托一次。

如果外层切面需要读取下游改写的参数，请检查参数传递方式。每轮委托都有自己的参数副本，内层替换参数不会改写外层的参数槽。通过指针或切片底层数组写入的内容仍可见。

## 升级已有的 Around

已在用 `src/aop` 的项目可保留 `aop.Bind` 和 `//hyperf:aspect`。将旧切面的 `next` 形参换为 `p aop.Point`，需要上下文时在它之前声明 `ctx context.Context`。下表列出常见用法。

| 原有行为 | 新写法 |
| --- | --- |
| 直接委托 | `p.Proceed()`，需要替换本轮上下文时用 `p.ProceedContext(child)` |
| 读取业务参数 | `aop.Arg[T](p, "name")` |
| 接收多个返回值 | 委托返回错误，业务结果用 `aop.Result[T](p, i)` 读取并检查 `ok` |
| 替换业务返回值 | 用 `aop.SetResult(p, i, value)` 写回，单值可用 `aop.SetValue(p, value)` |

目标没有末尾 `error` 时切面也不能返回错误。参考[读取结果和替换上下文](aop-examples.md#5-环绕切面)。手动调用 `InvokeContext` 等桥接时，委托参数改用 `func(context.Context) error`。旧的 `src/aspect` 包和 weave 包装方法不受此变更影响。

## 固定公开行为

在原有示例项目中添加 `modules/catalog/reader_test.go`。测试通过公开入口调用，能发现内部调用绕过鉴权的问题。

~~~go
package catalog

import "testing"

func TestReadThrough(t *testing.T) {
	r := NewReader()
	if got, err := r.ReadThrough(t.Context(), "42"); got != "item:42" || err != nil {
		t.Fatalf("read: %q, %v", got, err)
	}
	if got, err := r.ReadThrough(t.Context(), "private"); got != "" || err == nil || err.Error() != "denied" {
		t.Fatalf("guard: %q, %v", got, err)
	}
}
~~~

~~~sh
hf generate .
go test -count=1 ./modules/catalog
go run . catalog read 42
~~~

确认返回 `item:42`。审计依次记录进入 ReadThrough、进入 ReadOne、退出 ReadOne、退出 ReadThrough。保存当前源码和生成文件，便于回退。

## 更换目标和切面

用下列代码替换 `modules/catalog/reader.go`。将两个私有实现改为公开方法，保留内部的 `r.ReadOne` 调用。审计通过 `p.Meta().Method` 获取方法名，优先级 100 使它包围优先级 10 的守卫。两个精确模式限定审计范围，以后新增的 Read 方法需要显式加入。守卫按参数名绑定 key，返回错误即可阻断调用。

~~~go
package catalog

import (
	"context"
	"errors"
	"log/slog"

	"github.com/hyperf/hf/src/aop"
)

type Reader struct{}

func NewReader() *Reader { return &Reader{} }

func audit(ctx context.Context, p aop.Point) error {
	name := p.Meta().Method
	slog.InfoContext(ctx, "begin", "method", name)
	defer slog.InfoContext(ctx, "end", "method", name)
	return p.Proceed()
}

func guard(key string) error {
	if key == "private" {
		return errors.New("denied")
	}
	return nil
}

var _ = aop.Bind(aop.Match("Reader.ReadOne", "Reader.ReadThrough"), aop.Around(audit, 100))
var _ = aop.Require(aop.Bind((*Reader).ReadOne, aop.Before(guard, 10)))

func (r *Reader) ReadOne(_ context.Context, key string) (string, error) {
	return "item:" + key, nil
}

func (r *Reader) ReadThrough(ctx context.Context, key string) (string, error) {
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

如果原切面依赖实例状态，可在 Point 切面中通过 `aop.Receiver[*Reader](p)` 读取接收者，并检查第二个返回值。

本例已迁走包内全部 weave 目标。确认 `modules/catalog/zz_hyperf_weave.gen.go` 只含旧包装后，将它移出项目，否则生成器会报告 `no //hyperf:weave targets`。部分迁移时保留其他目标和对应规则，调整匹配范围并重新生成包装。避免为同一公开方法同时声明两套入口。

## 验证和发布

~~~sh
hf generate .
hf check .
hf aop explain ./modules/catalog Reader.ReadOne
hf go test -race -count=1 ./modules/catalog
hf go run . catalog read 42
hf build .
./dist/app catalog read 42
~~~

检查 explain 先列出 audit，再列出 guard。开发命令与发布产物都应返回 `item:42`，日志顺序与迁移前一致。单独执行 `./dist/app catalog read private` 应输出 `denied` 并以非零状态退出，拒绝路径也有两层审计。

将 CI 的测试入口改为 `hf go test ./...`。可单独运行 `go test -count=1 ./modules/catalog` 验证防漏保护。由于 guard 使用了 `aop.Require`，预期在包初始化时出现 `required binding was not woven`。没有该保护的绑定会被原生 Go 跳过。

回退时恢复旧源码和包装文件，撤销为该目标新增的绑定，执行 `hf generate .` 并重跑原测试。若项目还有其他编译期绑定，继续使用 hf 运行和发布。
