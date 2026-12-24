# M15 · 依赖注入、切面和组件扩展

[请求作用域](scope.md) · [切面注入](aspects.md) · [Hyperf 语义对照](parity.md) · [测试记录](../../plans/m15/README.md)

本轮沿用同一个应用容器。组件声明写在 Go 源码中，`hf generate` 生成类型化装配和切面包装，`hf check` 在编译前后核对生成结果。运行时按应用、请求或命令管理实例。第三方扩展通过 Go 包引入，更新后需要重新编译并重启。

## 运行一个组件

在仓库根目录运行。命令使用临时目录，不修改当前工程。

~~~bash
export GOWORK=off
work=$(mktemp -d)
go build -o "$work/hf" ./src/cmd/hf
"$work/hf" new "$work/app" example.org/catalog
cd "$work/app"
../hf make component welcome
../hf explain component:welcome
../hf explain 'GET /components/welcome/{value}'
../hf check
go run . component:welcome 深圳
~~~

预期返回 `welcome:深圳`。查看 `modules/component_welcome/entry.go` 可以找到配置、接口、服务、请求对象、切面、生命周期钩子及两个入口。执行 `go run . serve 127.0.0.1:19503` 后，访问 `GET /components/welcome/42` 得到 `welcome:42`。空白或超过 64 个 Unicode 码点时，HTTP 返回 422，命令返回错误。路径参数只解码一次。

| 命令 | 作用 |
| --- | --- |
| `hf make component NAME [DIR]` | 生成自包含的本地组件并装配。名称规则沿用 `hf make module` |
| `hf component add IMPORT_PATH [DIR]` | 为选定的包生成带标记的空白导入，发现该包的配置与声明 |
| `hf component list [DIR]` | 核对当前装配，列出显式引入的组件包路径。本地自动发现的业务包不在此清单中 |
| `hf component remove IMPORT_PATH [DIR]` | 只移除 CLI 创建并且未被编辑的导入文件。重新装配失败时恢复该文件 |
| `hf explain TARGET [DIR]` | 从命令名、完整路由、完整声明名或绑定的接口名追溯依赖、源文件和生命周期。装配过期时先执行 `hf generate` |

## 让一个实现负责指定接口

在 [shop 订单模块](../../src/modules/checkout/orders.go) 中，写入入口接收 `OrderWriter`，补偿命令仍可使用 `*Service`。两者共享同一个对象。在仓库根目录用 `go run ./src/cmd/hf explain 'POST /orders' .` 查看生成的选择结果。

~~~go
type OrderWriter interface {
    Submit(context.Context, *Request) (*Result, error)
}

//hyperf:bind OrderWriter
func NewService(db *sql.DB, bus *event.NamedDispatcher) *Service {
    return &Service{db, bus}
}

//hyperf:provide scoped
func NewRequest(context.Context) *Request { return &Request{} }
~~~

- `bind` 本身声明构造器。目标为本包导出的非空、非泛型接口，也可使用导出的接口别名。每个接口只能显式绑定一次。显式绑定优先于基于方法集和优先级的推断。没有显式绑定时，最高优先级并列会报错。
- `di.Bind[OrderWriter, *Service]` 可用于手工装配。`di.Get` 按具体类型和接口读取同一实例。`di.Make` 重建根对象并共享已有依赖。需要登记释放函数的构造器请使用容器或作用域管理，避免通过 `Make` 获取这类资源。
- `scoped` 的第一个参数必须是 `context.Context`，之后为启动时可解析的依赖。允许返回 `T`、`(T, error)` 或 `(T, func() error, error)`。路由和命令可以直接注入精确的 `T`。共享服务或监听器应注入 `*di.Scoped[T]`，在调用中传入同一 `ctx` 取值。若同时有共享和作用域提供者，直接注入优先使用共享类型，显式包装器可消除歧义。
- `//hyperf:weave Render once self.guard:100` 让切面通过接收者读取注入的策略。`once` 限制本次调用内每层的下一步最多执行一次。详见[切面语义](aspects.md)。

## 将组件拆成独立 Go 模块

接着上面的 Bash 会话执行，保持工作目录在新生成的 `app` 中。这个例子用本地 `replace` 复现第三方模块安装，不需要发布包。

~~~bash
mv modules/component_welcome ../greetings
../hf generate
cat >../greetings/go.mod <<'MOD'
module example.org/greetings

go 1.26.0

require github.com/huangdijia/hyperf-go v0.0.0
MOD
go mod edit -require=example.org/greetings@v0.1.0 -replace=example.org/greetings=../greetings
../hf component add example.org/greetings
../hf component list
../hf explain component:welcome
go run . component:welcome 42
../hf component remove example.org/greetings
../hf check
~~~

`v0.0.0` 在此由宿主的 `replace` 指向离线框架。发布真实组件时应在组件的 `go.mod` 选择可解析的框架版本，在宿主项目锁定依赖，按项目策略审核来源。`hf component` 不代替版本管理，不卸载模块文件，也不会替开发者执行升级。未被使用的模块可在审核后通过 `go mod tidy` 清理。

## 组件作者约定

1. 在导入包的顶层提供 `func ConfigProvider() map[string]any`。将默认值放在独立命名空间下。启动时按配置优先级降序、包路径及文件声明顺序合并。重复标量可能合并为列表，构造器应验证最终类型。
2. 对外导出构造器、接口、命令和路由。`NewX` 返回 `*X` 时可以按约定发现。使用 `//hyperf:ignore` 排除辅助构造器。监听、启动、切面和路由沿用主应用声明。依赖和切面无需塞入 PHP 风格的可执行配置数组。
3. 编译前在组件自己的仓库运行 `hf weave` 和 `hf weave-check`，提交生成的 `zz_hyperf_weave.gen.go`。宿主按当前 Go 构建所选的源码和依赖只读检查外部包装，不写模块缓存。缺失、过期或类型不符会阻止装配。
4. 仅对信任的包启用扩展。宿主的 `modules/` 中需要独立的带标记导入，等价写法如下。普通依赖及传递依赖不会自动登记为框架组件。Go 包本身的 `init` 仍遵循语言规则。

~~~go
package plugins

//hyperf:component
import _ "example.org/greetings"
~~~

手写注册由应用管理，移除后重新生成。CLI 只管理自己生成的文件。若同名命令、路由冲突或依赖缺失，先查看错误中的源文件和声明位置，再用 `hf inspect` 查看已成功装配的清单。不要并行执行多个修改同一目录的生成命令。

## 验证与参考

[组件离线演练](../../scripts/m15-demo.sh) 将脚手架迁移到独立 Go 模块，测试装配、拒绝陈旧包装、停用和回退。[PHP 对照](parity.md) 记录两种语言的实例缓存、同优先级选择和切面差异。

[Hyperf 在线文档](https://hyperf.wiki/3.1/) · [依赖注入](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/di.md) · [切面](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/aop.md) · [ConfigProvider](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/component-guide/configprovider.md)
