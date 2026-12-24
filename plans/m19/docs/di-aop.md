# M19 · DI 绑定与 AOP 方法选择

## 何时让接口与实现分别缓存

[M15 实测](../../m15/docs/parity.md) 发现，Hyperf 将接口名和实现类名当作两个缓存键。迁移时先看构造函数会创建什么。若两个入口应共用一个连接池，继续用 `di.Bind`。若两个入口应持有独立的本地状态，可改用 [`di.BindSeparate`](../../../src/di/bind.go)。

~~~go
// newPrimary 的签名是 func(*di.Container) (*Primary, error)。
// *Primary 实现 Store，构造时通过 di.Get 取共享依赖。
c, err := di.Build(
    di.BindSeparate[Store, *Primary],
    func(r *di.Registry) error { return di.Provide(r, newPrimary) },
    provideDependencies,
)
if err != nil {
    return err
}
defer c.Close()
~~~

| 行为 | `Bind` | `BindSeparate` |
| --- | --- | --- |
| 同一键反复 `Get` | 返回该键的缓存 | 返回该键的缓存 |
| 对接口和实现分别 `Get` | 共用实现实例 | 按键各调用一次构造函数 |
| 启动后 `Make` | 重新构造根对象 | 重新构造根对象 |
| 构造时 `Get` 依赖 | 共享 | 共享 |

Go 在 `Build` 期间构造全部注册项。即使只访问接口，也会预先构造实现键对应的对象。Hyperf 在首次解析时构造。若工厂主动返回同一指针，独立缓存也不会复制对象。`ProvideResource` 为每次获取登记释放动作，启动失败时按逆序回滚。启动后 `Make` 取得带释放函数的资源会立即释放并报 `ErrResourceScope`。原有绑定和生成代码继续共享目标。此次未实现按名称动态重绑、任意构造参数覆盖和属性注入。

## 选择一个接收者上的方法

[`aspect.BindRules`](../../../src/aspect/rules.go) 在装配时按完整方法名选择切面。每条规则可指定多个模式，`*` 匹配零个或多个字符，区分大小写。一条规则命中多个模式只执行一次。优先级数值大的在外层，同优先级按声明顺序执行。每次调用会重新构造选中的链，沿用 `InvokeOnce` 每层最多委托一次的限制。

~~~go
// guard 和 prefix 均为 aspect.Around[string, string]。
rules := []aspect.Rule[string, string]{
    {Methods: []string{"readOne"}, Priority: 10, Advice: guard},
    {Methods: []string{"read*", "readOne"}, Priority: 100, Advice: prefix},
}
read, err := aspect.BindRules("readOne", reader.readOne, rules...)
if err != nil {
    return "", err
}
return read(ctx, "42")
~~~

只对调用返回的入口生效。直接调用 `reader.readOne` 会绕过切面。每个入口需单独绑定，规则只接受方法名和星号，不扫描类名、注解或其他包。切面自身持有的共享状态仍需同步。PHP 用优先队列排序，未将同优先级的顺序纳入跨语言一致性结论。两端的重复委托也只沿用 M15 已测边界。

## 同输入实测

[Go 测试](../../../src/di/di_aspect_test.go) 把同一组操作序列和调用参数通过标准输入交给 [PHP 工程](../../../src/fixtures/m19/di/probe.php)。每次复制 Composer 元数据，在临时目录加载已安装依赖并生成代理。PHP 检查 `hyperf/di` 版本和 `Reader` 的实际代理文件。两端按对象首次出现次序编号，保留所有根对象引用，逐项比对身份编号、依赖共享标记、返回值和调用轨迹。

- DI 共 10 次操作。依次对接口、实现执行两轮 `get`，随后按接口 `make/get`、实现 `make/get`、接口 `make`、实现 `make` 调用。两端根编号均为 `1,2,1,2,3,1,4,2,5,6`，6 个根共享同一依赖。
- AOP 共 6 次调用。`readOne("42")` 头尾各一次，中间依次使用 `readOne("private")`、`readAll("private")`、`write("private")` 和 `readOne("")`。两端返回值和轨迹全部一致。`readOne` 先加 `tenant/` 前缀，再由守卫检查改写后的参数。拒绝时跳过方法体并执行外层收尾。`readAll` 只加前缀，`write` 直接执行方法体。
- [DI 本地测试](../../../src/di/separate_test.go) 另测两个资源生命周期和四种无效依赖图。[AOP 本地测试](../../../src/aspect/rules_test.go) 另测 32 个并发调用和八种无效配置。两项不计入 PHP 差分样本。

在仓库根目录运行。第二条命令要求 `HYPERF_PHP_HOME` 是已安装隔离环境的绝对路径，其中包含 `bin/php`、`root/composer.json`、`root/composer.lock` 和 `root/vendor`。启用后缺依赖、代理生成失败或任一差分不符都会使测试失败。

~~~sh
GOWORK=off go test -race -mod=readonly -count=1 -run '^TestM19' ./src/di ./src/aspect
GOWORK=off M19_PHP=1 go test -race -mod=readonly -count=1 -v -run '^TestM19' ./src/di ./src/aspect
~~~

基线为 Hyperf v3.2.9 的 [DI 文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/di.md)、[AOP 文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/aop.md)、[Container.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/Container.php)、[Aspect.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/Aop/Aspect.php)、[ProxyTrait.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/Aop/ProxyTrait.php) 和 [ProceedingJoinPoint.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/di/src/Aop/ProceedingJoinPoint.php)。
