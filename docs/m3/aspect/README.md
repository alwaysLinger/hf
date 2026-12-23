# aspect · 自调用如何进入切面

Hyperf 3.2.9 只给公开方法 `step` 配置一个环绕切面。实际生成的代理保留 `outer` 中的 `$this->step($error)`，在 `step` 内调用 `self::__proxyCall`。因此内部调用与直接调用都触发一次切面。Go 中若仅给嵌入对象的外层类型新增 `Step`，原接收者的 `Outer` 仍调用原来的 `Step`。

| Go 构造方式 | 直接调用成功 | 内部调用失败 |
| --- | --- | --- |
| 无切面 | body | outer → body |
| 仅包装外层对象 | before:step → body → after:ok → finally | outer → body |
| 将切面注入目标方法 | before:step → body → after:ok → finally | outer → before:step → body → catch:abort → finally |

## 实现

[aspect.go](../../../src/archive/m3/aspect/aspect.go) 的 `Bind(name, body, advice...)` 在构造期组合带类型的 `Method[In, Out]`。首个环绕函数位于最外层，接收方法名和可委托的下一层函数。无切面时返回原方法，绑定为空时返回错误。

[Go 探针](../../../src/archive/m3/aspect/cmd/probe/main.go) 的构造函数将 `aspect.Bind("step", t.body, advice...)` 的结果保存在目标对象的私有字段。所有路径都通过 `Step` 进入这个字段，`Outer` 调用 `t.Step`。主体和切面共享单次调用的记录，容器单例上不保存请求轨迹。成功时切面记录返回值，失败时交还原 error，最后通过 defer 清理。顺序及错误身份由切面实现决定。

## 验证

从 Go 模块根目录执行。PHP 需要与框架运行环境一致的 CLI、Swoole、pcntl、proc_open、可用的临时目录及已安装依赖的 Composer 项目。

~~~sh
go test -race ./aspect/...
go test -v -run TestWrapperMissesSelfCall ./aspect/cmd/probe
php -d swoole.use_shortname=Off aspect/probe.php /path/to/vendor/autoload.php
go run ./aspect/cmd/probe
~~~

[PHP 入口](../../../src/archive/m3/aspect/probe.php) 复用 G0-E 的四个 [PHP 源文件](../../../src/archive/m3/aspect/fixture)，分别在两个临时项目和独立子进程中运行，链接既有 vendor。它验证版本、源码与代理加载路径、文件摘要及代理自调用。两个探针各输出 16 项，覆盖有无切面、容器取对象或初始化后直接构造、直接或内部调用、成功或抛错。逐项比较调用轨迹、返回值与异常对象身份。PHP 抛出的 RuntimeException 映射为 Go 返回的 error。

[独立负例](../../../src/archive/m3/aspect/cmd/probe/main_test.go) 在两种结果下分别检查三种构造方式的两条调用路径。实测再用 Go 的 `-overlay` 临时将 `Outer` 中的 `t.Step(ctx, c)` 改为 `t.body(ctx, c)`，成功和失败两条内部调用断言均失败。跨语言结果仅有织入组的四条内部调用出现差异，直接调用仍通过。正式探针仅输出无切面组与正确注入组。

## 适用范围

此处验证公开实例方法与单切面。Go 端需让所有构造入口显式接线；绕过构造函数或直接调用主体会破坏约定。没有自动扫描、代码生成、PHP 类替换、优先级推导及 panic 转换。多层绑定次序仅为 Go API 约定，未验证 Hyperf 多切面、私有或静态方法、继承、生产缓存行为。

上游参考路径为 `docs/zh-cn/aop.md`、`src/di/src/ClassLoader.php`、`src/di/src/Aop/ProxyManager.php`、`src/di/src/Aop/ProxyTrait.php` 和 `src/di/src/Aop/ProceedingJoinPoint.php`。
