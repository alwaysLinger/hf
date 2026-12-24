# M15 · 请求和命令的依赖作用域

[作用域实现](../../../src/di/scope.go) · [内核入口](../../../src/kernel/app.go) · [作用域测试](../../../src/di/scope_test.go) · [内核测试](../../../src/kernel/scope_test.go)

同一个订单请求中的事件监听器、中间件和处理器可以共用一个工作单元。下一个请求得到独立实例。把工厂交给容器，在执行操作时通过当前 Go 上下文获取实例。

| 使用方式 | 实例创建时机 | 回收责任 |
| --- | --- | --- |
| `di.Get[T]` | 启动时构造，每个容器共享 | 容器关闭时逆序执行已登记的释放函数 |
| `(*di.Lazy[T]).Get()` | 第一次读取，每个延迟工厂共享 | 在容器中登记 `Close`，或由工厂持有者关闭 |
| `(*di.Scoped[T]).Get(ctx)` | 当前作用域内首次使用这个工厂 | 内核在 HTTP 请求或命令结束时关闭作用域 |
| `di.Make[T]` | 每次重新构造根对象，共享已有依赖 | 调用方负责瞬时资源 |

## 从请求读取实例

以下代码可以放进应用的 `modules/batch/entry.go`。生成器把带有 `//hyperf:provide scoped` 的构造函数包装为 `di.NewScoped` 工厂，由容器保存，每次请求最多创建一个批次。每个批次只在当前处理器中串行使用。

~~~go
package batch

import (
    "context"
    "net/http"
    "strconv"

    "github.com/huangdijia/hyperf-go/src/di"
    "github.com/huangdijia/hyperf-go/src/web"
)

type Batch struct{ Items []string }

//hyperf:provide scoped
func NewBatch(ctx context.Context) (*Batch, func() error, error) {
    b := new(Batch)
    release := func() error {
        b.Items = nil
        return nil
    }
    return b, release, nil
}

//hyperf:route GET /batch/{id}
func Add(r *http.Request, batches *di.Scoped[*Batch]) (web.Response, error) {
    b, err := batches.Get(r.Context())
    if err != nil {
        return web.Response{}, err
    }
    b.Items = append(b.Items, r.PathValue("id"))
    return web.Text(200, strconv.Itoa(len(b.Items))), nil
}
~~~

执行 `hf generate` 再启动应用。连续访问两次 `GET /batch/42`，每次都返回 `1`。同一作用域内，同一工厂指针共享实例，两个返回相同 Go 类型的工厂依然独立。工厂保证并发构造只发生一次，实例本身的并发读写需要自行同步。

## 生命周期与错误处理

- `kernel.Build` 和 `BuildContext` 为每个 HTTP 请求创建新作用域，覆盖接收、处理和结束事件。HTTP 清理发生在响应提交后，清理失败记录到服务端日志。释放函数返回的错误中不要包含凭据或业务数据。
- 从装配完成的 `app.Call` 或 `app.Commands[name]` 每调用一次就创建新作用域。命令错误与释放错误合并返回，可用 `errors.Is` 判断。命令发生 panic 时仍执行清理，原 panic 继续传播。
- 同一工厂首次构造失败、返回类型化 nil 或 panic 时，当前作用域缓存该错误。若同时返回释放函数，会立即回收部分资源。首次构造使用发起者的上下文，取消其他等待者只中断各自的等待。
- 构造过程中获取其他作用域服务时，继续传递工厂参数中的 `ctx`，否则依赖环检测会失去调用关系。自引用和跨 goroutine 的循环等待返回 `di.ErrScopeCycle`。没有作用域返回 `di.ErrNoScope`，关闭后返回 `di.ErrScopeClosed`。
- 关闭时先取消上下文，等待构造结束，再按照成功获取资源的逆序回收。一个释放函数出错或 panic 不会阻止后续回收。并发关闭只清理一次。构造函数要响应取消，构造和释放函数均不可递归关闭自己的作用域。

## 管理异步任务

长驻命令只有一个命令作用域。逐条消费消息时，在每条消息的处理函数中单独创建作用域。独立调用 `web.NewServer` 的项目也需显式管理作用域。

~~~go
func handle(parent context.Context, work func(context.Context) error) (err error) {
    ctx, owner := di.WithScope(parent)
    defer func() { err = errors.Join(err, owner.Close()) }()
    return work(ctx)
}
~~~

这个函数还需要导入 `errors`。嵌套作用域继承上层取消信号并使用独立的实例表。所有使用实例的 goroutine 都应在退出作用域前结束。取消上下文不会代替手动创建的作用域所有者调用 `Close`。

在仓库根目录复测。

~~~bash
GOWORK=off go test -race -count=1 -v ./src/di ./src/kernel -run '^TestM15Scope'
~~~
