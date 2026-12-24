# 依赖注入与实例作用域

用 `di.Provide[T]` 注册构造函数，接口绑定时把 `T` 写成接口类型。在构造函数中通过 `di.Get[依赖类型](c)` 获取共享依赖。`di.Build` 先收集所有注册项，再构造每种服务，因此可先声明使用方、后声明依赖。完整示例见 [Go 探针](../../../src/archive/m1/di/cmd/probe/main.go)。

| 操作 | Hyperf 3.2.9 | 本包 |
| --- | --- | --- |
| 接口注入 | 用 `DefinitionSource` 绑定实现，反射读取构造参数 | 用泛型注册接口，由构造函数显式取依赖 |
| 共享实例 | 首次 `get` 按标识解析并缓存 | `Build` 预先解析，`Get` 按类型复用 |
| 新建实例 | `make` 再次解析根定义，引用依赖走 `get` | 启动后 `Make` 再次调用根构造函数，内部 `Get` 继续取共享实例 |
| 缺少绑定 | 已声明的未绑定接口不可实例化 | 未注册类型返回错误，包括具体类型 |

工厂自行决定是否返回新对象。查询同一容器时，探针的工厂在两次共享读取和一次新建中给出票号 `1, 1, 2`。这些结果只比较可见的实例和依赖关系。PHP 首次访问时调用工厂，Go 启动时已调用一次。可变状态要跨调用共享时，应注册指针或由指针实现的接口。

Go 在构建时拒绝重复绑定、循环依赖和空服务。启动期间用 `Own` 登记的资源会在构造函数返回错误或调用 `Close` 时逆序释放。宿主应在停止服务并等待请求退出后关闭容器。`Make` 产生的临时资源由调用方释放。工厂与可变服务需自行保证并发安全。未移植 PHP 的自动装配、参数覆盖、运行时改绑、属性注入或 AOP。

## 验证

在模块根目录运行。两个探针各自构造容器，对照 12 项结果。只有缺失绑定用例处理预期的具体失败，成功解析该接口或遇到其他错误均会中断探针。

~~~bash
go test -race ./di/...
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off di/probe.php "$HYPERF_PHP_HOME/root/vendor/autoload.php"
go run ./di/cmd/probe
~~~

上游依据为 Hyperf v3.2.9 的 [docs/zh-cn/di.md](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/di.md) 和 `src/di/src` 下的 [Container.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Container.php)、[DefinitionSource.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/DefinitionSource.php)、[Reference.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Definition/Reference.php)、[ObjectResolver.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Resolver/ObjectResolver.php) 与 [FactoryResolver.php](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Resolver/FactoryResolver.php)。
